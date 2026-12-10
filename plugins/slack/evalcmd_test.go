package slack

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestEvalTasksRefusesTheFlagsOnlyRunReads(t *testing.T) {
	e := evalEnv{Out: io.Discard, Err: io.Discard}
	for _, flag := range []string{"--bar", "--judge-tier"} {
		err := e.slackEvalTasks(context.Background(), []string{flag, "0.8", "--out", t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
			t.Errorf("tasks %s: %v, want the flag refused", flag, err)
		}
	}
}

func TestEvalExportRefusesTargetsWithAWindow(t *testing.T) {
	e := evalEnv{Out: io.Discard, Err: io.Discard}
	err := e.slackEvalExport(context.Background(), []string{"--targets", "t.jsonl", "--since", "2026-10-01", "--out", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "--targets") {
		t.Fatalf("%v, want --targets refused beside --since", err)
	}
}
