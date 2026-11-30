package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type dumps struct {
	mu   sync.Mutex
	runs []string
}

func (d *dumps) dump(name string, at time.Time) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	path := fmt.Sprintf("/state/goroutines-%s-%d.txt", name, len(d.runs))
	d.runs = append(d.runs, name+"@"+at.Format(time.RFC3339))
	return path, nil
}

func (d *dumps) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.runs)
}

type logLines struct {
	mu  sync.Mutex
	all []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all = append(l.all, fmt.Sprintf(format, args...))
}

func (l *logLines) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.all)
}

func TestAJobStuckPastItsTimeoutIsLoggedOnceWithAGoroutineDump(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const timeout = 15 * time.Minute
		release := make(chan struct{})
		j := newJob("sweep", time.Hour, timeout, func(context.Context) (string, string, error) {
			<-release
			return "", "", nil
		})
		var d dumps
		var log logLines
		var warned warnLog
		j.dump = d.dump
		var changes atomic.Int32
		j.onStatus = func() { changes.Add(1) }
		start := time.Now()
		var wg sync.WaitGroup
		defer wg.Wait()
		defer close(release)
		wg.Go(func() { j.once(context.Background(), log.logf, warned.warn) })

		time.Sleep(timeout + stuckGrace - time.Second)
		synctest.Wait()
		if d.count() != 0 {
			t.Fatalf("a run %s past its timeout, within the grace, was dumped", stuckGrace-time.Second)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if d.count() != 1 || d.runs[0] != "sweep@"+start.Add(timeout+stuckGrace).Format(time.RFC3339) {
			t.Fatalf("dumps %v, want one of sweep at its timeout plus the grace", d.runs)
		}
		got := log.get()
		if len(got) != 1 || !strings.Contains(got[0], "/state/goroutines-sweep-0.txt") || !strings.Contains(got[0], "past its 15m0s timeout") {
			t.Fatalf("logged %q, want one line naming the dump and the timeout", got)
		}
		if st := j.status(); !st.Running || !st.Stuck || st.Dump != "/state/goroutines-sweep-0.txt" {
			t.Fatalf("status %+v, want running and stuck with the dump", st)
		}
		if w := warned.get(); len(w) != 1 || w[0].name != "sweep" || !strings.Contains(w[0].text, "past its 15m0s timeout") {
			t.Fatalf("warned %+v, want one warning of the stuck job", w)
		}
		if changes.Load() != 1 {
			t.Fatalf("the status changed %d times, want once when the run was reported stuck", changes.Load())
		}
		time.Sleep(10 * time.Hour)
		synctest.Wait()
		if d.count() != 1 || len(log.get()) != 1 {
			t.Fatalf("a run stuck for hours was dumped %d times and logged %q", d.count(), log.get())
		}
	})
}

type warning struct{ name, text string }

type warnLog struct {
	mu  sync.Mutex
	all []warning
}

func (w *warnLog) warn(name, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.all = append(w.all, warning{name, text})
}

func (w *warnLog) get() []warning {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.all)
}

// jumpClock reads the wall clock ahead by jump, as after the machine slept:
// Go's timers, and so a run's deadline, stopped meanwhile.
type jumpClock struct {
	mu   sync.Mutex
	jump time.Duration
}

func (c *jumpClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.jump)
}

func (c *jumpClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

func TestARunSpanningASleepIsNotStuck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const timeout = 15 * time.Minute
		clock := &jumpClock{}
		j := newJob("sweep", time.Hour, timeout, func(context.Context) (string, string, error) {
			time.Sleep(time.Minute)
			clock.mu.Lock()
			clock.jump = time.Hour
			clock.mu.Unlock()
			time.Sleep(timeout - 2*time.Minute)
			return "", "", nil
		})
		j.clock = clock
		var d dumps
		j.dump = d.dump
		j.once(context.Background(), func(string, ...any) {}, func(string, string) {})
		if d.count() != 0 {
			t.Fatalf("a run within its timeout whose wall-clock age spans a sleep was dumped: %v", d.runs)
		}
	})
}

func TestAStuckRunThatFailsClearsItsWarning(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		j := newJob("t", time.Hour, time.Minute, func(context.Context) (string, string, error) {
			time.Sleep(time.Minute + stuckGrace + time.Second)
			return "", "", errors.New("boom")
		})
		var d dumps
		var warned warnLog
		j.dump = d.dump
		j.once(context.Background(), func(string, ...any) {}, warned.warn)
		w := warned.get()
		if len(w) != 2 || w[0].text == "" || w[1] != (warning{"t", ""}) {
			t.Fatalf("warned %+v, want the stuck warning then its clearing", w)
		}
		if st := j.status(); st.Running || st.Stuck {
			t.Fatalf("status %+v after the run ended, want neither running nor stuck", st)
		}
	})
}

func TestARunWhoseDaemonStopsIsNotStuck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		j := newJob("t", time.Hour, time.Minute, func(context.Context) (string, string, error) {
			cancel()
			time.Sleep(time.Minute + stuckGrace + time.Second)
			return "", "", nil
		})
		var d dumps
		j.dump = d.dump
		j.once(ctx, func(string, ...any) {}, func(string, string) {})
		if d.count() != 0 {
			t.Fatalf("a run whose daemon stopped was dumped at its own deadline: %v", d.runs)
		}
	})
}

func TestARunEndingWithinTheGraceWritesNoDump(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Minute
		j := newJob("t", time.Hour, timeout, func(context.Context) (string, string, error) {
			time.Sleep(timeout + stuckGrace - time.Second)
			return "", "", nil
		})
		var d dumps
		j.dump = d.dump
		j.once(context.Background(), func(string, ...any) {}, func(string, string) {})
		time.Sleep(time.Hour)
		synctest.Wait()
		if d.count() != 0 || j.status().Dump != "" {
			t.Fatalf("a run that ended within the grace was dumped: %v", d.runs)
		}
	})
}

func TestTheNextRunClearsTheLastDump(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var calls int
		j := newJob("t", time.Hour, time.Minute, func(context.Context) (string, string, error) {
			calls++
			if calls == 1 {
				time.Sleep(time.Minute + stuckGrace + time.Second)
			}
			return "", "", nil
		})
		var d dumps
		j.dump = d.dump
		j.once(context.Background(), func(string, ...any) {}, func(string, string) {})
		if j.status().Dump == "" {
			t.Fatal("the stuck run left no dump in the status")
		}
		j.once(context.Background(), func(string, ...any) {}, func(string, string) {})
		if st := j.status(); st.Dump != "" {
			t.Fatalf("status %+v after a run within its timeout, want no dump", st)
		}
	})
}

func TestWriteDumpWritesTheGoroutinesAndKeepsTheLastFew(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Date(2026, 11, 30, 4, 24, 56, 0, time.UTC)
	var paths []string
	for i := range keptDumps + 2 {
		path, err := writeDump(dir, "ingest:github", at.Add(time.Duration(i)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	if want := filepath.Join(dir, "goroutines-ingest%3Agithub-20261130T042456Z.txt"); paths[0] != want {
		t.Fatalf("first dump at %s, want %s", paths[0], want)
	}
	raw, err := os.ReadFile(paths[len(paths)-1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "goroutine ") || !strings.Contains(string(raw), "TestWriteDumpWritesTheGoroutinesAndKeepsTheLastFew") {
		t.Fatalf("the dump holds no full goroutine stacks:\n%.500s", raw)
	}
	var others []string
	for _, job := range []string{"sweep", "ingest-github", "ingest", "*", "[", "a b/c"} {
		for i := range keptDumps {
			other, err := writeDump(dir, job, at.Add(time.Duration(i)*time.Minute))
			if err != nil {
				t.Fatalf("%s: %v", job, err)
			}
			others = append(others, other)
		}
	}
	left, err := filepath.Glob(filepath.Join(dir, "goroutines-*"))
	if err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Clone(paths[2:]), others...); !slices.Equal(left, slices.Sorted(slices.Values(want))) {
		t.Fatalf("left %v, want the last %d of the job and the other job's", left, keptDumps)
	}
}
