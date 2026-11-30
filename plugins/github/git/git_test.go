package git

import (
	"context"
	"testing"

	"github.com/wloophq/wloop/pkg/procgroup/procgrouptest"
)

func TestExecReturnsWhenAGrandchildHoldsItsOutput(t *testing.T) {
	t.Parallel()
	bin := procgrouptest.Script(t)
	procgrouptest.ReturnsByWaitDelay(t, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), procgrouptest.Deadline)
		defer cancel()
		_, err := Exec{Bin: bin}.Upstream(ctx, t.TempDir())
		return err
	})
}
