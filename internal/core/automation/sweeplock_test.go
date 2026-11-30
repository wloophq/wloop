package automation_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wloophq/wloop/internal/core/lock"
)

func TestASweepWaitingOnTheLockGivesUpAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, sweepWF("close", idle, "session.close"))
		r.put(s1, "a")
		var loop lock.Mutex
		loop.Lock()
		const budget = 15 * time.Minute
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		defer cancel()
		start := time.Now()
		_, _, err := r.e.Sweep(ctx, &loop)
		if took := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || took != budget {
			t.Fatalf("Sweep = %v after %s, want the deadline's error after %s", err, took, budget)
		}
		if len(r.steps.Ran()) != 0 {
			t.Errorf("a sweep that never took the lock ran %+v", r.steps.Ran())
		}
		if loop.TryLock() {
			t.Fatal("the sweep freed a lock another holder keeps")
		}
		loop.Unlock()
		if !loop.TryLock() {
			t.Fatal("the sweep left the lock taken")
		}
	})
}
