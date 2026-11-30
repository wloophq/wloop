package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/wloophq/wloop/pkg/procgroup/procgrouptest"
)

func TestShellRunnersReturnWhenAGrandchildHoldsTheirOutput(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(context.Context, string, ...string) ([]byte, error){"sh": execSh, "stdout": execStdout} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			procgrouptest.Returns(t, func() error {
				ctx, cancel := context.WithTimeout(context.Background(), procgrouptest.Deadline)
				defer cancel()
				_, err := run(ctx, "/bin/sh", "-c", procgrouptest.Hang)
				return err
			})
		})
	}
}

func TestTheOpenerLeavesTheAppItStartsRunning(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	if _, err := execOpen(context.Background(), "/bin/sh", "-c", `sleep 30 >/dev/null 2>&1 & echo $! > "$1"`, "sh", pidFile); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("the app the opener started was stopped: %v", err)
	}
}

func TestTheOpenerReturnsWhenTheAppHoldsItsOutput(t *testing.T) {
	t.Parallel()
	procgrouptest.ReturnsByWaitDelay(t, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), procgrouptest.Deadline)
		defer cancel()
		_, err := execOpen(ctx, "/bin/sh", "-c", procgrouptest.Hang)
		return err
	})
}
