package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"time"
)

// keptDumps is how many goroutine dumps of one job the state dir keeps.
const keptDumps = 5

const (
	dumpStamp     = "20060102T150405Z"
	dumpStampGlob = "????????T??????Z"
)

var dumpName = strings.NewReplacer(":", "-", "/", "-", " ", "-")

// writeDump writes every goroutine's stack to a file in dir named for job
// and at, removes the job's dumps older than the last keptDumps, and returns
// the file's path.
func writeDump(dir, job string, at time.Time) (string, error) {
	prefix := "goroutines-" + dumpName.Replace(job) + "-"
	path := filepath.Join(dir, prefix+at.UTC().Format(dumpStamp)+".txt")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	werr := pprof.Lookup("goroutine").WriteTo(f, 2)
	if err := errors.Join(werr, f.Close()); err != nil {
		return "", fmt.Errorf("writing %s: %w", path, err)
	}
	old, err := filepath.Glob(filepath.Join(dir, prefix+dumpStampGlob+".txt"))
	if err != nil {
		return path, err
	}
	slices.Sort(old)
	for _, p := range old[:max(len(old)-keptDumps, 0)] {
		_ = os.Remove(p)
	}
	return path, nil
}

func (s *Server) dumpGoroutines(job string, at time.Time) (string, error) {
	return writeDump(s.deps.StateDir, job, at)
}
