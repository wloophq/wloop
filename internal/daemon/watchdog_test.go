package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
		j.dump = d.dump
		start := time.Now()
		var wg sync.WaitGroup
		defer wg.Wait()
		defer close(release)
		wg.Go(func() { j.once(context.Background(), log.logf, func(string, string) {}) })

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
		if st := j.status(); !st.Running || st.Dump != "/state/goroutines-sweep-0.txt" {
			t.Fatalf("status %+v, want running with the dump", st)
		}
		time.Sleep(10 * time.Hour)
		synctest.Wait()
		if d.count() != 1 || len(log.get()) != 1 {
			t.Fatalf("a run stuck for hours was dumped %d times and logged %q", d.count(), log.get())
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
	if want := filepath.Join(dir, "goroutines-ingest-github-20261130T042456Z.txt"); paths[0] != want {
		t.Fatalf("first dump at %s, want %s", paths[0], want)
	}
	raw, err := os.ReadFile(paths[len(paths)-1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "goroutine ") || !strings.Contains(string(raw), "TestWriteDumpWritesTheGoroutinesAndKeepsTheLastFew") {
		t.Fatalf("the dump holds no full goroutine stacks:\n%.500s", raw)
	}
	other, err := writeDump(dir, "sweep", at)
	if err != nil {
		t.Fatal(err)
	}
	left, err := filepath.Glob(filepath.Join(dir, "goroutines-*"))
	if err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Clone(paths[2:]), other); !slices.Equal(left, slices.Sorted(slices.Values(want))) {
		t.Fatalf("left %v, want the last %d of the job and the other job's", left, keptDumps)
	}
}
