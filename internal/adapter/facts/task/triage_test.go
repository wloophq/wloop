package facttask_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

func TestTheTriageFactsReadTheAsksThePromiseAndTheExtraction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	me, ana := items.Person{Key: "chat:ME"}, items.Person{Key: "chat:ANA"}
	old := e.item(chatA, "i1", items.Open, monday.Add(-3*time.Hour), me)
	newer := e.item(chatA, "i2", items.Open, monday.Add(-time.Hour), me)
	theirs := e.item(chatA, "i3", items.Open, monday.Add(-9*time.Hour), ana)
	done := e.item(chatA, "i4", items.Resolved, monday.Add(-20*time.Hour), me)
	promised := monday.Add(7 * time.Hour)
	mine := task.Task{ID: "t-01", State: "next", Category: task.CategoryReady, Title: "a", Units: []unit.Unit{chatA},
		Items: []task.ItemRef{{Unit: chatA, Item: old.ID}, {Unit: chatA, Item: newer.ID}, {Unit: chatA, Item: theirs.ID}, {Unit: chatA, Item: done.ID}}}
	mine.SetProp("promised", task.Value{Time: promised}, task.WriterPerson, monday)
	e.task(mine)
	e.unextracted[chatA] = monday.Add(-12 * time.Minute)
	e.task(task.Task{ID: "t-02", State: "next", Category: task.CategoryReady, Title: "b", Units: []unit.Unit{chatB}})

	f := e.facts("t-01")
	if got := f["task.ask_age"]; got != 3*time.Hour {
		t.Errorf("task.ask_age %v, want the age of the oldest open ask to me", got)
	}
	if got, _ := f["task.askers"].([]string); !slices.Equal(got, []string{"chat:U9"}) {
		t.Errorf("task.askers %v, want the requester of the asks to me, once", got)
	}
	if got, _ := f["task.asker_names"].([]string); !slices.Equal(got, []string{"Uma Nove"}) {
		t.Errorf("task.asker_names %v, want the name of the requester of the asks to me, once", got)
	}
	if got, _ := f["task.promised"].(time.Time); !got.Equal(promised) {
		t.Errorf("task.promised %v, want %v", got, promised)
	}
	if got := f["task.extraction_lag"]; got != 12*time.Minute {
		t.Errorf("task.extraction_lag %v, want 12m", got)
	}

	f = e.facts("t-02")
	if f["task.ask_age"] != time.Duration(0) || len(f["task.askers"].([]string)) != 0 || len(f["task.asker_names"].([]string)) != 0 || !f["task.promised"].(time.Time).IsZero() ||
		f["task.extraction_lag"] != time.Duration(0) {
		t.Errorf("a task with no ask, promise or backlog: %v %v %v %v", f["task.ask_age"], f["task.askers"], f["task.promised"], f["task.extraction_lag"])
	}
}

func TestATaskIsOverdueWhileOpenPastItsDueDate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, c := range []struct {
		name     string
		due      time.Time
		category task.Category
		want     bool
	}{
		{"past", monday.Add(-time.Minute), task.CategoryReady, true},
		{"now", monday, task.CategoryInbox, true},
		{"later", monday.Add(time.Hour), task.CategoryReady, false},
		{"done", monday.Add(-time.Hour), task.CategoryDone, false},
		{"undated", time.Time{}, task.CategoryReady, false},
		{"today", time.Date(2026, 3, 2, 0, 0, 0, 0, brt), task.CategoryReady, false},
		{"yesterday", time.Date(2026, 3, 1, 0, 0, 0, 0, brt), task.CategoryReady, true},
	} {
		et := task.Task{ID: task.ID("t-" + c.name), Category: c.category, Title: c.name}
		if !c.due.IsZero() {
			et.SetProp("due", task.Value{Time: c.due}, task.WriterPlugin, monday)
		}
		f, err := e.p.TaskFacts(context.Background(), et)
		if err != nil {
			t.Fatal(err)
		}
		if got := f["task.overdue"]; got != c.want {
			t.Errorf("%s: task.overdue %v, want %v", c.name, got, c.want)
		}
	}
}

func TestADatedTaskWakesItsWorkflowsWhenItTurnsOverdue(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := task.Task{ID: "t-today", State: "next", Category: task.CategoryReady, Title: "today"}
	today.SetProp("due", task.Value{Time: time.Date(2026, 3, 2, 0, 0, 0, 0, brt)}, task.WriterPlugin, monday)
	e.task(today)
	timed := task.Task{ID: "t-timed", State: "next", Category: task.CategoryReady, Title: "timed"}
	timed.SetProp("due", task.Value{Time: monday.Add(20 * time.Hour)}, task.WriterPlugin, monday)
	e.task(timed)
	list := func() time.Time {
		t.Helper()
		if _, err := e.p.List(context.Background(), unit.Task); err != nil {
			t.Fatal(err)
		}
		return e.p.Due()
	}
	if got, want := list(), time.Date(2026, 3, 3, 0, 0, 0, 0, brt); !got.Equal(want) {
		t.Fatalf("due %v, want the end of t-today's day %v", got, want)
	}
	if f := e.facts("t-today"); f["task.overdue"] != false {
		t.Fatalf("t-today is overdue during its day: %v", f["task.overdue"])
	}
	e.clock.now = time.Date(2026, 3, 3, 0, 0, 0, 0, brt)
	if got, want := list(), monday.Add(20*time.Hour); !got.Equal(want) {
		t.Fatalf("due %v, want t-timed's due %v", got, want)
	}
	if f := e.facts("t-today"); f["task.overdue"] != true {
		t.Fatalf("t-today is not overdue once its day ended: %v", f["task.overdue"])
	}
}
