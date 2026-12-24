//go:build windows

package hooks

import (
	"errors"
	"os"
	"time"

	"github.com/YoanWai/agent-manager/internal/pwsh"
	"github.com/YoanWai/agent-manager/internal/status"
	"golang.org/x/sys/windows"
)

// installScriptExt names the install script PowerShell runs; -File
// accepts nothing but .ps1.
const installScriptExt = ".install.ps1"

// hookPrefix runs an encoded script. Claude Code runs a hook under Git
// Bash when it has one and PowerShell otherwise; this line, with base64
// holding no shell metacharacters, parses the same in bash, PowerShell
// and cmd, and powershell.exe ships with every Windows install.
const hookPrefix = "powershell.exe -NoProfile -NonInteractive -EncodedCommand "

func statusCommand(state string) string {
	return hookPrefix + pwsh.EncodedCommand("[IO.File]::WriteAllText($env:"+EnvStatusFile+", '"+state+"')")
}

// readAgent sets $a to the agent_id of the hook's input, which Claude Code
// sets only for a background agent.
const readAgent = "$a=([Console]::In.ReadToEnd()|ConvertFrom-Json).agent_id; "

// readStatus sets $s to what the status file holds, empty without one.
const readStatus = "$s=''; try{$s=[IO.File]::ReadAllText($env:" + EnvStatusFile + ")}catch{}; "

// askCommand writes waiting, naming the background agent that asks.
func askCommand() string {
	return hookPrefix + pwsh.EncodedCommand(readAgent+"[IO.File]::WriteAllText($env:"+EnvStatusFile+", ('"+status.Waiting+" '+$a).Trim())")
}

// noticeCommand writes waiting unless the file already holds one, whose
// agent the notice does not name.
func noticeCommand() string {
	return hookPrefix + pwsh.EncodedCommand(readStatus+"if($s -notlike '"+status.Waiting+"*'){[IO.File]::WriteAllText($env:"+EnvStatusFile+", '"+status.Waiting+"')}")
}

// toolCommand writes working, unless a background agent would overwrite a
// waiting that it did not raise.
func toolCommand() string {
	return hookPrefix + pwsh.EncodedCommand(readAgent+readStatus+
		"if(-not $a -or $s -notlike '"+status.Waiting+"*' -or $s -eq \""+status.Waiting+" $a\"){[IO.File]::WriteAllText($env:"+EnvStatusFile+", '"+status.Working+"')}")
}

func sessionEndCommand() string {
	return hookPrefix + pwsh.EncodedCommand("Remove-Item -LiteralPath $env:"+EnvStatusFile+" -ErrorAction SilentlyContinue")
}

// installScriptContent carries a BOM so Windows PowerShell 5.1 reads a
// non-ASCII command as UTF-8.
func installScriptContent(body string) []byte {
	return pwsh.ScriptFile(body)
}

// mailboxRetry bounds how long a mailbox read or move waits out another
// handle on the file.
const mailboxRetry = 2 * time.Second

// Windows refuses to open a file another process is replacing, and to
// replace or move one another process has open, failing with access
// denied or a sharing violation until that handle closes; a mailbox the
// writer and the poller share retries rather than reading as absent or
// dropping the write.
func retryShared(op func() error) error {
	deadline := time.Now().Add(mailboxRetry)
	for delay := time.Millisecond; ; delay = min(2*delay, 10*time.Millisecond) {
		err := op()
		if err == nil || !transientShare(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
	}
}

func transientShare(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func readMailbox(path string) (raw []byte, err error) {
	err = retryShared(func() error {
		raw, err = os.ReadFile(path)
		return err
	})
	return raw, err
}

func moveMailbox(from, to string) error {
	return retryShared(func() error { return os.Rename(from, to) })
}
