// Package procgrouptest checks that a runner of child processes returns
// once its context ends, even when the child left a grandchild holding its
// output open.
package procgrouptest

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Hang is the shell line of a child that starts a grandchild holding the
// child's stdout and stderr open for a minute, then waits for it.
const Hang = "sleep 60 & wait"

// Script writes an executable that runs Hang whatever its arguments, for a
// runner whose binary a test sets, and returns its path.
func Script(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hang")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+Hang+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// Deadline is the context timeout a test gives the runner.
const Deadline = 100 * time.Millisecond

// hangGuard only fails a runner that hangs; one that returns does so well
// within it.
const hangGuard = 10 * time.Second

// Returns fails t unless run returns within the guard; run gives the
// runner a context ending after Deadline.
func Returns(t testing.TB, run func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a runner whose context ended returned no error")
		}
	case <-time.After(hangGuard):
		t.Fatalf("the runner did not return %s after its context ended: a grandchild holds its output", hangGuard)
	}
}
