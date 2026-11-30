package daemon

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"time"
)

// keptDumps is how many goroutine dumps of one job the state dir keeps.
const keptDumps = 5

const dumpStamp = "20060102T150405Z"

// writeDump writes every goroutine's stack to a file in dir named for job
// and at, removes the job's dumps older than the last keptDumps, and returns
// the file's path. The job's name is escaped, so no two jobs share a prefix.
func writeDump(dir, job string, at time.Time) (string, error) {
	prefix := "goroutines-" + url.QueryEscape(job) + "-"
	path := filepath.Join(dir, prefix+at.UTC().Format(dumpStamp)+".txt")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	werr := pprof.Lookup("goroutine").WriteTo(f, 2)
	if err := errors.Join(werr, f.Close()); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return path, err
	}
	var old []string
	for _, e := range entries {
		stamp, ok := strings.CutSuffix(strings.TrimPrefix(e.Name(), prefix), ".txt")
		if !strings.HasPrefix(e.Name(), prefix) || !ok {
			continue
		}
		if _, err := time.Parse(dumpStamp, stamp); err == nil {
			old = append(old, e.Name())
		}
	}
	slices.Sort(old)
	for _, name := range old[:max(len(old)-keptDumps, 0)] {
		_ = os.Remove(filepath.Join(dir, name))
	}
	return path, nil
}

func (s *Server) dumpGoroutines(job string, at time.Time) (string, error) {
	return writeDump(s.deps.StateDir, job, at)
}
