package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestEverySourceFileIsUnderTheCap(t *testing.T) {
	over, err := oversized("../../..")
	testenv.Must(t, err)
	if len(over) > 0 {
		t.Fatalf("source files at or over %d lines; split them by concern: %q", maxLines, over)
	}
}

func TestOversized(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, lines int) {
		testenv.Must(t, os.WriteFile(filepath.Join(dir, name), []byte(strings.Repeat("\n", lines)), 0o644))
	}
	write("small.go", maxLines-1)
	write("big.go", maxLines)
	write("big_test.go", maxLines*2)
	over, err := oversized(dir)
	testenv.Must(t, err)
	if want := []string{"big.go (1000)"}; !reflect.DeepEqual(over, want) {
		t.Fatalf("over = %q, want %q", over, want)
	}
}
