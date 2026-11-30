package cli

import (
	"context"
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
