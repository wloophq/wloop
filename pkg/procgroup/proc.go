// Package procgroup runs child processes that may fork, such as an agent's
// CLI, so that stopping the child stops what it started.
package procgroup

import (
	"errors"
	"os/exec"
	"time"
)

// grace is what Grace returns; the package's tests shorten it.
var grace = 5 * time.Second

// Grace is how long Run and RunInGroup wait for a child's output after it
// exits or its context ends, and a group has after SIGTERM before SIGKILL.
func Grace() time.Duration { return grace }

// exited is err of a finished cmd, nil when the child exited 0 and only the
// grace's expiry, with a process it left holding its output, failed Wait.
func exited(cmd *exec.Cmd, err error) error {
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		return nil
	}
	return err
}
