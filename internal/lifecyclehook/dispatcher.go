package lifecyclehook

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/YoanWai/agent-manager/internal/store"
)

const (
	QueueCap    = 64
	Workers     = 4
	DrainCall   = 12 * time.Second
	DrainCreate = 45 * time.Second
	// DrainQuit bounds the drain when a long-lived process exits. It is
	// one hook's longest timeout, past which running trees are cancelled.
	DrainQuit = 30 * time.Second
)

// Options configures the one dispatcher a process owns.
type Options struct {
	ConfigDir string
	Store     *store.Store
	Version   string
	Show      func(command string)
}

// Dispatcher runs hooks off the caller's goroutine. The queue is a slice
// rather than a channel so a worker can skip an event whose session is
// already running and start a different session's event. Events that have
// not started are capped at QueueCap; the ones a worker has claimed are
// not part of that count.
type Dispatcher struct {
	configDir string
	db        *store.Store
	version   string
	show      func(command string)
	root      context.Context
	cancel    context.CancelFunc

	mu       sync.Mutex
	cond     *sync.Cond
	waiting  []Event
	running  map[string]struct{}
	active   int
	started  bool
	stopping bool
	shutdown bool
	wg       sync.WaitGroup

	loadMu sync.Mutex
	// cache serves the last load while size and mtime are unchanged. A
	// rewrite in the same second that keeps the same size leaves both
	// unchanged, so that rewrite is served on the next event. An atomic
	// rename usually changes both.
	cache hookCache

	failMu    sync.Mutex
	failWG    sync.WaitGroup
	failAt    map[string]time.Time
	claimed   map[string]bool
	shownErr  map[string]bool
	configErr string
	configSet bool
}

type hookCache struct {
	set  bool
	mod  time.Time
	size int64
	file File
	err  error
}

func New(opts Options) *Dispatcher {
	d := &Dispatcher{
		configDir: opts.ConfigDir,
		db:        opts.Store,
		version:   opts.Version,
		show:      opts.Show,
		running:   map[string]struct{}{},
		failAt:    map[string]time.Time{},
		claimed:   map[string]bool{},
		shownErr:  map[string]bool{},
	}
	d.root, d.cancel = context.WithCancel(context.Background())
	d.cond = sync.NewCond(&d.mu)
	return d
}

func (d *Dispatcher) Emit(ev Event) { d.TryEmit(ev) }

// TryEmit queues one event and reports whether it did. A dispatcher that is
// shutting down refuses it. An event dropped from a full queue counts as
// accepted, because the drop is recorded as a hook failure.
func (d *Dispatcher) TryEmit(ev Event) bool {
	d.mu.Lock()
	if d.shutdown {
		d.mu.Unlock()
		return false
	}
	d.startLocked()
	if len(d.waiting) >= QueueCap {
		if !d.allow(ev.Name) {
			d.mu.Unlock()
			return true
		}
		d.failWG.Add(1)
		d.mu.Unlock()
		go func() {
			defer d.failWG.Done()
			d.writeAllowed(ev.Name, ev, "", "queue full, dropped "+ev.Name, "")
		}()
		return true
	}
	d.waiting = append(d.waiting, ev)
	d.cond.Signal()
	d.mu.Unlock()
	return true
}

func (d *Dispatcher) startLocked() {
	if d.started {
		return
	}
	d.started = true
	for range Workers {
		d.wg.Add(1)
		go d.worker()
	}
}

// Close runs queued hooks until they finish or ctx ends. On the deadline
// it cancels hooks that have started and drops the rest.
func (d *Dispatcher) Close(ctx context.Context) {
	d.mu.Lock()
	if d.shutdown {
		d.mu.Unlock()
		return
	}
	d.shutdown = true
	started := d.started
	d.mu.Unlock()
	defer d.failWG.Wait()
	defer d.cancel()
	if !started {
		return
	}
	idle := make(chan struct{})
	go func() {
		d.mu.Lock()
		for len(d.waiting) > 0 || d.active > 0 {
			d.cond.Wait()
		}
		d.mu.Unlock()
		close(idle)
	}()
	select {
	case <-idle:
		d.mu.Lock()
		d.stopping = true
		d.mu.Unlock()
		d.cond.Broadcast()
		d.wg.Wait()
	case <-ctx.Done():
		d.mu.Lock()
		dropped := d.waiting
		d.waiting = nil
		d.stopping = true
		d.mu.Unlock()
		d.cancel()
		d.cond.Broadcast()
		d.wg.Wait()
		for _, ev := range dropped {
			if d.allow(ev.Name) {
				d.writeAllowed(ev.Name, ev, "", "dropped on close", "")
			}
		}
	}
}

func (d *Dispatcher) worker() {
	defer d.wg.Done()
	for {
		ev, ok := d.take()
		if !ok {
			return
		}
		d.dispatch(ev)
		d.finish(ev.Session.ID)
	}
}

func (d *Dispatcher) take() (Event, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for {
		if d.stopping {
			return Event{}, false
		}
		if i, ok := d.next(); ok {
			ev := d.waiting[i]
			d.waiting = append(d.waiting[:i], d.waiting[i+1:]...)
			d.running[ev.Session.ID] = struct{}{}
			d.active++
			return ev, true
		}
		d.cond.Wait()
	}
}

func (d *Dispatcher) next() (int, bool) {
	if d.active >= Workers {
		return 0, false
	}
	for i, ev := range d.waiting {
		if _, busy := d.running[ev.Session.ID]; busy {
			continue
		}
		return i, true
	}
	return 0, false
}

func (d *Dispatcher) finish(id string) {
	d.mu.Lock()
	delete(d.running, id)
	d.active--
	d.cond.Broadcast()
	d.mu.Unlock()
}

func (d *Dispatcher) dispatch(ev Event) {
	file, err := d.load()
	if err != nil || !file.Found {
		return
	}
	line := Line(ev, d.version)
	env := Env(ev)
	for _, hook := range file.Hooks {
		if !match(hook, ev) {
			continue
		}
		d.announce(hook)
		ctx, cancel := context.WithTimeout(d.root, hook.Timeout)
		output, runErr := run(ctx, hook.Command, env, line)
		timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		if runErr != nil {
			reason := runErr.Error()
			if timedOut {
				reason = "timed out after " + hook.Timeout.String()
			}
			d.record(ev, hook.Command, reason, output)
		}
	}
}

func (d *Dispatcher) load() (File, error) {
	// Held through the report, so the notice always matches the cache.
	d.loadMu.Lock()
	defer d.loadMu.Unlock()
	path := hooksPath(d.configDir)
	info, statErr := os.Stat(path)
	var mod time.Time
	var size int64
	missing := errors.Is(statErr, os.ErrNotExist)
	if statErr != nil && !missing {
		d.noteConfig(statErr.Error())
		return File{Path: path, Found: true}, statErr
	}
	if statErr == nil {
		mod, size = info.ModTime(), info.Size()
	}
	if !d.cache.set || !d.cache.mod.Equal(mod) || d.cache.size != size || d.cache.file.Found == missing {
		file, loadErr := Load(d.configDir)
		d.cache = hookCache{set: true, mod: mod, size: size, file: file, err: loadErr}
	}
	// A hit reports too, so a notice the store refused once is written later.
	if d.cache.err != nil {
		d.noteConfig(d.cache.err.Error())
	} else {
		d.noteConfig("")
	}
	return d.cache.file, d.cache.err
}

func (d *Dispatcher) announce(hook Hook) {
	fp := Fingerprint(hook.Event, hook.Command)
	d.failMu.Lock()
	settled := d.claimed[fp] || d.shownErr[fp]
	d.failMu.Unlock()
	if settled {
		return
	}
	fresh, err := d.db.ClaimHookShown(fp)
	d.failMu.Lock()
	if err != nil {
		// A store that cannot answer counts as unshown, once per process.
		fresh = !d.shownErr[fp]
		d.shownErr[fp] = true
	} else {
		d.claimed[fp] = true
	}
	d.failMu.Unlock()
	if fresh && d.show != nil {
		d.show(hook.Event + ": " + strings.Join(hook.Command, " "))
	}
}
