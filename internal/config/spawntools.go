package config

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
)

// CLINames is every configured agent CLI in picker order, leaving out a
// CLI this OS cannot run.
func (c Config) CLINames() []string {
	names := make([]string, 0, len(c.CLIs))
	for name, cli := range c.CLIs {
		if cli.CheckSupported(name) == nil {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(c.CLIs[a].Order, c.CLIs[b].Order), cmp.Compare(a, b))
	})
	return names
}

// CheckSupported refuses a CLI this OS cannot run, by the name it is
// configured under.
func (cli CLI) CheckSupported(name string) error {
	return cli.checkSupported(runtime.GOOS, name)
}

func (cli CLI) checkSupported(goos, name string) error {
	if goos == "windows" && cli.NotOnWindows != "" {
		return fmt.Errorf("%s is not supported on Windows: %s", name, cli.NotOnWindows)
	}
	return nil
}

// Daemons is how the arguments of each CLI's shared daemon begin.
func (c Config) Daemons() [][]string {
	var daemons [][]string
	for _, cli := range c.CLIs {
		if len(cli.Daemon) > 0 {
			daemons = append(daemons, cli.Daemon)
		}
	}
	return daemons
}

// EnabledCLIs is the create-session picker: configured CLIs minus any the
// user hid in settings. Existing sessions keep their CLI even when hidden.
func (c Config) EnabledCLIs(hidden map[string]bool) []string {
	all := c.CLINames()
	if len(hidden) == 0 {
		return all
	}
	out := make([]string, 0, len(all))
	for _, name := range all {
		if !hidden[name] {
			out = append(out, name)
		}
	}
	return out
}

// DefaultCLI is the CLI a new session runs when none is named: the
// settings choice while it is still enabled, else the first enabled one.
func (c Config) DefaultCLI(chosen string, hidden map[string]bool) string {
	enabled := c.EnabledCLIs(hidden)
	if len(enabled) == 0 {
		return ""
	}
	if slices.Contains(enabled, chosen) {
		return chosen
	}
	return enabled[0]
}
