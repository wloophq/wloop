package tasks_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

func TestASyncFoldsAConversationsPerItemTasksIntoOne(t *testing.T) {
	r := newMergeRig(t)
	older := task.Task{ID: task.DerivedID(askThread, "s:one"), State: "inbox", Category: task.CategoryInbox, Title: "do s:one",
		Units: []unit.Unit{askThread}, Items: []task.ItemRef{{Unit: askThread, Item: "s:one"}}, Origin: task.OriginDerived, Created: t0, Updated: t0}
	newer := older
	newer.ID, newer.Title, newer.Items, newer.Created, newer.Updated = task.DerivedID(askThread, "s:two"), "do s:two",
		[]task.ItemRef{{Unit: askThread, Item: "s:two"}}, t0.Add(time.Minute), t0.Add(time.Minute)
	if err := r.store.Apply(context.Background(), []task.Change{{Op: task.OpCreate, Task: older}, {Op: task.OpCreate, Task: newer}}); err != nil {
		t.Fatal(err)
	}
	r.items.byUnit[askThread] = []items.Item{owed(askThread, "s:one"), owed(askThread, "s:two")}
	r.clock.t = t0.Add(time.Hour)
	r.sync(t, askThread)
	kept, gone := r.task(t, older.ID), r.task(t, newer.ID)
	if !kept.Open() || !slices.Equal(kept.Items, []task.ItemRef{{Unit: askThread, Item: "s:one"}, {Unit: askThread, Item: "s:two"}}) {
		t.Fatalf("the oldest task holds the conversation's asks: %+v", kept)
	}
	if gone.Open() || len(gone.Items)+len(gone.Resolved) != 0 {
		t.Fatalf("the other gave its ask away and closed: %+v", gone)
	}
}

func TestAGateOnAConversationWhoseTaskIsDoneReopensIt(t *testing.T) {
	r := newMergeRig(t)
	r.items.byUnit[askThread] = []items.Item{owed(askThread, "s:ask")}
	r.sync(t, askThread)
	it := owed(askThread, "s:ask")
	settled(&it)
	r.items.byUnit[askThread] = []items.Item{it}
	r.clock.t = t0.Add(2 * time.Hour)
	r.sync(t, askThread)
	if e := r.task(t, askTaskID); e.Open() {
		t.Fatalf("its ask resolved: %+v", e)
	}
	id, found, err := r.svc.ReopenOwn(context.Background(), askThread)
	if err != nil || !found || id != askTaskID {
		t.Fatalf("reopen %s %v %v", id, found, err)
	}
	if e := r.task(t, askTaskID); e.Category != task.CategoryReady || !e.Changed {
		t.Fatalf("the conversation's task: %+v", e)
	}
}
