package tmux

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// ArmedCapture reads one pane's screen through a forked tmux client, on a
// server where a control client's own capture cannot be used (see
// Control.PrintedCaptureLeaks), without making each read wait for a tmux
// process to start.
//
// A forked capture-pane costs what starting tmux costs, and a frame waits
// for it: on a slow machine that is most of the time between a key and its
// echo. So the client for the next read is started as soon as the last one
// has answered, with the capture queued behind a wait-for on a channel only
// this reader knows. A read then signals that channel over the control
// client, which is one line on a pipe already open, and takes what the
// waiting client prints. The capture is of the pane at that moment, by a
// client that is not a control client, so its text is freed and no other
// client is told anything.
//
// tmux keeps a channel that was waited on and then signaled until the server
// exits, and frees one that is signaled first and waited on after. So once
// it is released the client signals its own channel and waits on it again
// before it captures, which leaves the server nothing per read.
type ArmedCapture struct {
	driver *Driver
	id     string
	// name is this reader's part of its channel names. It is random: a
	// channel a reader of an earlier manager left signaled, under a name
	// this one came to use, would answer a read with the screen as it was
	// when the client started.
	name string

	mu     sync.Mutex
	next   *armedClient
	closed bool
}

// armedClient is one tmux client, waiting on its channel or already done.
type armedClient struct {
	channel string
	end     context.CancelFunc
	out     bytes.Buffer
	done    chan struct{}
	err     error
}

var armedSeq atomic.Uint64

var errArmedCaptureClosed = errors.New("tmux capture-pane: the reader was closed")

// ArmCapture returns a reader for the agent pane of session id. Nothing
// starts until Arm or the first Read.
func (d *Driver) ArmCapture(id string) *ArmedCapture {
	return &ArmedCapture{driver: d, id: id, name: fmt.Sprintf("am_read_%d_%016x", os.Getpid(), rand.Uint64())}
}

// Arm starts the first client ahead of the first Read, for a caller that
// knows a read is coming and has something else to wait for meanwhile.
func (a *ArmedCapture) Arm() { go a.arm() }

// Read returns the pane's screen as a forked capture-pane -p -e prints it.
// The client that reads is released over control.
func (a *ArmedCapture) Read(ctx context.Context, control *Control) (string, error) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return "", errArmedCaptureClosed
	}
	client := a.next
	a.next = nil
	a.mu.Unlock()
	if client == nil {
		// The first read, or one that came before the next client was
		// started: this one finds its channel already signaled when it gets
		// there, and the read costs what a plain forked capture costs.
		client = a.startArmed()
	}
	if client == nil {
		return a.driver.CapturePaneContext(ctx, a.id)
	}
	if _, err := control.commandContext(ctx, "wait-for -S "+client.channel, 1); err != nil {
		go client.abandon(a.driver)
		return "", err
	}
	select {
	case <-client.done:
	case <-ctx.Done():
		// Signaled, so it captures once and ends on its own. Ended here it
		// might not have reached the server yet, and its signal would stay.
		go client.finish()
		return "", fmt.Errorf("tmux capture-pane: %w", ctx.Err())
	}
	client.end()
	go a.arm()
	if client.err != nil {
		// The session is gone, or the client was ended from outside while
		// it waited. A plain capture tells which, with tmux's own words.
		return a.driver.CapturePaneContext(ctx, a.id)
	}
	return client.out.String(), nil
}

// arm starts the client the next Read will release.
func (a *ArmedCapture) arm() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.next != nil {
		return
	}
	a.next = a.startArmed()
}

// Close lets the waiting client go, over control. It is safe from another
// goroutine than the one reading, and comes before control is closed.
func (a *ArmedCapture) Close(ctx context.Context, control *Control) {
	a.mu.Lock()
	a.closed = true
	client := a.next
	a.next = nil
	a.mu.Unlock()
	if client == nil {
		return
	}
	// A reader closed before its control client ever opened has none, and
	// one whose control client is already gone, as a command canceled in
	// flight leaves it, cannot be signaled over it. Either way nothing has
	// signaled its client yet.
	if control == nil || control.exited() {
		client.release(a.driver)
		return
	}
	if _, err := control.commandContext(ctx, "wait-for -S "+client.channel, 1); err != nil {
		client.abandon(a.driver)
		return
	}
	select {
	case <-client.done:
	case <-ctx.Done():
	}
	client.end()
}

// startArmed starts a client that waits on a channel of its own, clears the
// channel once it is released, and then captures the pane. It is started
// outside the gate: it is not a control client and nothing it does is told
// to one, and a gate held while it waits would hold every attach behind it.
// Nil means it could not be started.
func (a *ArmedCapture) startArmed() *armedClient {
	d := a.driver
	ctx, end := context.WithCancel(context.Background())
	client := &armedClient{
		channel: fmt.Sprintf("%s_%d", a.name, armedSeq.Add(1)),
		end:     end,
		done:    make(chan struct{}),
	}
	cmd := d.commandContext(ctx, listArgs(commandList(
		[]string{"wait-for", client.channel},
		[]string{"wait-for", "-S", client.channel},
		[]string{"wait-for", client.channel},
		captureCommand(a.id, 0),
	))...)
	configureBoundedCommand(cmd)
	endWithManager(cmd)
	cmd.Stdout = &client.out
	if err := cmd.Start(); err != nil {
		end()
		return nil
	}
	go func() {
		client.err = cmd.Wait()
		close(client.done)
	}()
	return client
}

// abandon ends a client whose signal over the control client failed. That
// signal may still have reached the server, and a second one would undo it,
// so the client gets a moment to show that it was released first.
func (c *armedClient) abandon(d *Driver) {
	select {
	case <-c.done:
		c.end()
		return
	case <-time.After(armedGrace):
	}
	c.release(d)
}

// release ends a client nobody will read and nothing has signaled. Signaled,
// it captures once and exits; killed while it waits, the server would keep
// its place in the queue until the server itself exits. The control client
// that would have signaled it is gone or busy, so a forked client does.
func (c *armedClient) release(d *Driver) {
	select {
	case <-c.done:
		// Ended from outside before anything let it go. A signal now would
		// stay on the server with no client left to take it.
		c.end()
		return
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), CommandTimeout)
	defer cancel()
	if _, err := d.runContext(ctx, "wait-for", "-S", c.channel); err == nil {
		select {
		case <-c.done:
		case <-ctx.Done():
		}
	}
	c.end()
}

// finish lets a client that was signaled run to its end, and ends it if it
// has not got there in the time any tmux command is given.
func (c *armedClient) finish() {
	select {
	case <-c.done:
	case <-time.After(CommandTimeout):
	}
	c.end()
}

// armedGrace is how long a client that may already have been released is
// given to end before it is signaled again: several times what tmux takes
// to start on a slow machine.
const armedGrace = 200 * time.Millisecond
