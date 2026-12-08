// Package procgrouptest checks that a runner of child processes returns
// once its context ends, even when the child left a grandchild holding its
// output open.
package procgrouptest

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/wloophq/wloop/pkg/procgroup"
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

// Returns fails t unless run, given a context ending after Deadline, returns
// an error before procgroup's grace: the group was killed, rather than its
// output abandoned once the grace expired.
func Returns(t testing.TB, run func() error) {
	t.Helper()
	returnsWithin(t, procgroup.Grace(), run)
}

// ReturnsByWaitDelay fails t unless run, given a context ending after
// Deadline, returns an error within a few seconds past procgroup's grace,
// for a runner that keeps its child in its own group (procgroup.RunInGroup).
func ReturnsByWaitDelay(t testing.TB, run func() error) {
	t.Helper()
	returnsWithin(t, procgroup.Grace()+5*time.Second, run)
}

// returnsWithin waits for run however long it takes, which the grandchild's
// minute bounds, so no goroutine of the test outlives it.
func returnsWithin(t testing.TB, within time.Duration, run func() error) {
	t.Helper()
	done := make(chan error, 1)
	var running sync.WaitGroup
	running.Go(func() { done <- run() })
	t.Cleanup(running.Wait)
	select {
	case err := <-done:
		if err == nil {
			t.Error("a runner whose context ended returned no error")
		}
	case <-time.After(within):
		t.Fatalf("the runner did not return %s after its context ended: a grandchild holds its output", within)
	}
}
