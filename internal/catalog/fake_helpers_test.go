package catalog

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestMain turns the test binary into a stand-in CLI when CATALOG_FAKE names
// one, so every reader talks to a real process.
func TestMain(m *testing.M) {
	if fake := os.Getenv("CATALOG_FAKE"); fake != "" {
		if err := runFake(fake); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func readRows(ctx context.Context, command, dir string, vars map[string]string) (Catalog, error) {
	rows, err := PrintedRows(ctx, command, dir, vars, regexp.MustCompile(`^\S+$`))
	if err != nil {
		return Catalog{}, err
	}
	var cat Catalog
	for _, row := range rows {
		cat.Models = append(cat.Models, Model{ID: row})
	}
	return cat, nil
}

// writePid publishes pid at path whole, so a reader never sees half of it.
func writePid(path string, pid int) error {
	if err := os.WriteFile(path+".tmp", []byte(strconv.Itoa(pid)), 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func runFake(name string) error {
	switch name {
	case "exit":
		os.Exit(3)
	case "silent":
		// A bare select{} trips the runtime's deadlock check and exits.
		time.Sleep(time.Hour)
	case "stubborn":
		signal.Ignore(syscall.SIGTERM)
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CATALOG_FAKE=stubborn-child")
		if err := child.Start(); err != nil {
			return err
		}
		if err := writePid(os.Getenv("CATALOG_CHILD_PID"), child.Process.Pid); err != nil {
			return err
		}
		time.Sleep(time.Hour)
	case "stubborn-child":
		signal.Ignore(syscall.SIGTERM)
		time.Sleep(time.Hour)
	case "orphaning":
		// Leaves a child that ignores the stop and holds none of the
		// server's pipes, then ends at the stop itself.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "CATALOG_FAKE=stubborn-child")
		if err := child.Start(); err != nil {
			return err
		}
		if err := writePid(os.Getenv("CATALOG_CHILD_PID"), child.Process.Pid); err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		return nil
	case "catalog-host":
		// Stands in for a manager that dies without stopping its servers.
		proc, err := StartArgs(os.Args[0], nil, os.TempDir(), true, nil, "CATALOG_FAKE=stubborn")
		if err != nil {
			return err
		}
		if err := writePid(os.Getenv("CATALOG_SERVER_PID"), proc.cmd.Process.Pid); err != nil {
			return err
		}
		time.Sleep(time.Hour)
	case "outdated":
		fmt.Println("0.84.2")
		return nil
	case "rows":
		fmt.Print("large\nmedium\nsmall\n")
		return nil
	case "leaks":
		fmt.Printf("refused %s as %s for this account, %s too\n", os.Getenv("CATALOG_TOKEN"), os.Getenv("CATALOG_FLAG"), os.Getenv("CATALOG_SHORT"))
		os.Exit(1)
	}
	return fmt.Errorf("no fake named %q", name)
}
