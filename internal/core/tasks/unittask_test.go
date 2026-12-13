package tasks_test

import (
	"context"
	"slices"
	"testing"
	"time"

	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/draft"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// perItemTasks stores the tasks one per ask an older release made of the thread's asks s:one and s:two.
func perItemTasks(t *testing.T, r *mrig) (older, newer task.Task) {
	t.Helper()
	older = task.Task{ID: task.DerivedID(askThread, "s:one"), State: "inbox", Category: task.CategoryInbox, Title: "do s:one",
		Units: []unit.Unit{askThread}, Items: []task.ItemRef{{Unit: askThread, Item: "s:one"}}, Origin: task.OriginDerived, Created: t0, Updated: t0}
	newer = older
	newer.ID, newer.Title, newer.Items, newer.Created, newer.Updated = task.DerivedID(askThread, "s:two"), "do s:two",
		[]task.ItemRef{{Unit: askThread, Item: "s:two"}}, t0.Add(time.Minute), t0.Add(time.Minute)
	if err := r.store.Apply(context.Background(), []task.Change{{Op: task.OpCreate, Task: older}, {Op: task.OpCreate, Task: newer}}); err != nil {
		t.Fatal(err)
	}
	r.items.byUnit[askThread] = []items.Item{owed(askThread, "s:one"), owed(askThread, "s:two")}
	return older, newer
}

func TestASyncFoldsAConversationsPerItemTasksIntoOne(t *testing.T) {
	r := newMergeRig(t)
	older, newer := perItemTasks(t, r)
	r.clock.t = t0.Add(time.Hour)
	r.sync(t, askThread)
	kept := r.task(t, older.ID)
	if !kept.Open() || !slices.Equal(kept.Items, []task.ItemRef{{Unit: askThread, Item: "s:one"}, {Unit: askThread, Item: "s:two"}}) {
		t.Fatalf("the oldest task holds the conversation's asks: %+v", kept)
	}
	if kept.Title != "do s:one (+1 more)" || !slices.Equal(kept.Prop("merged").List, []string{string(newer.ID)}) {
		t.Fatalf("the oldest task's title and merged tasks: %+v", kept)
	}
	if got := r.task(t, newer.ID); got.ID != older.ID {
		t.Fatalf("the other reads as %+v, want it merged into %s", got, older.ID)
	}
	if rec, ok, err := r.svc.MergeOf(context.Background(), newer.ID); err != nil || !ok || rec.Into != older.ID {
		t.Fatalf("merge record %+v %v %v", rec, ok, err)
	}
	if len(r.ended.ended) != 0 {
		t.Fatalf("ended %q", r.ended.ended)
	}
	r.clock.t = t0.Add(2 * time.Hour)
	r.items.byUnit[askThread] = append(r.items.byUnit[askThread], owed(askThread, "s:three"))
	r.sync(t, askThread)
	if got := r.task(t, older.ID); got.Title != "do s:one (+2 more)" || len(got.Items) != 3 {
		t.Fatalf("a new ask after the fold: %+v", got)
	}
	if !slices.Equal(r.stored(t), []task.ID{older.ID}) {
		t.Fatalf("stored %v", r.stored(t))
	}
}

func TestAFoldKeepsTheHeldDraftOfTheTaskItFolds(t *testing.T) {
	r := newMergeRig(t)
	ctx := context.Background()
	older, newer := perItemTasks(t, r)
	d, err := r.db.Drafts().Insert(ctx, draft.Draft{Unit: askThread, Task: string(newer.ID), Kind: "reply", Text: "on it", State: draft.Held, CreatedAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	g := r.open(t, gate.Gate{Name: "draft", Unit: askThread, Task: newer.ID, Subject: "draft:1"})
	r.clock.t = t0.Add(time.Hour)
	r.sync(t, askThread)
	if got, err := r.db.Drafts().Get(ctx, d.ID); err != nil || got.State != draft.Held || got.Task != string(older.ID) {
		t.Fatalf("the draft %+v %v, want held on %s", got, err, older.ID)
	}
	if got := r.gate(t, g.ID); got.Status != gate.Open || got.Task != older.ID {
		t.Fatalf("its gate %+v", got)
	}
	if len(r.ended.ended) != 0 {
		t.Fatalf("ended %q: a fold ends no task", r.ended.ended)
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

func TestAConversationIDismissedComesBackOnANewAskAndReadyOnceITakeItOn(t *testing.T) {
	r := newMergeRig(t)
	r.items.byUnit[askThread] = []items.Item{owed(askThread, "s:ask")}
	r.sync(t, askThread)
	r.clock.t = t0.Add(time.Hour)
	if _, err := r.svc.Do(context.Background(), askTaskID, coretasks.Request{Verb: task.VerbDismiss, Actor: task.ActorPerson, Source: "cockpit"}); err != nil {
		t.Fatal(err)
	}
	r.clock.t = t0.Add(2 * time.Hour)
	r.sync(t, askThread)
	if e := r.task(t, askTaskID); e.Category != task.CategoryDropped {
		t.Fatalf("the ask I dismissed, synced again: %+v", e)
	}
	again := owed(askThread, "s:again")
	again.CreatedAt = t0.Add(90 * time.Minute)
	r.items.byUnit[askThread] = append(r.items.byUnit[askThread], again)
	r.sync(t, askThread)
	if e := r.task(t, askTaskID); e.Category != task.CategoryInbox || !e.Changed || len(e.Items) != 2 {
		t.Fatalf("a new ask in the conversation I dismissed: %+v", e)
	}
	for i := range r.items.byUnit[askThread] {
		it := &r.items.byUnit[askThread][i]
		it.Kind, it.Basis, it.Assignees = items.Todo, items.SelfAssigned, []items.Person{meP}
	}
	r.clock.t = t0.Add(3 * time.Hour)
	r.sync(t, askThread)
	if e := r.task(t, askTaskID); e.Category != task.CategoryReady || e.State != "next" {
		t.Fatalf("both asks taken on: %+v", e)
	}
}

func TestAGateOnAConversationIDismissedBringsItBack(t *testing.T) {
	ctx := context.Background()
	dismiss := coretasks.Request{Verb: task.VerbDismiss, Actor: task.ActorPerson, Source: "cockpit"}
	for name, c := range map[string]struct {
		mod  func(*items.Item)
		want task.Category
	}{
		"an ask I have not accepted": {func(*items.Item) {}, task.CategoryInbox},
		"an ask I accepted": {func(it *items.Item) {
			it.Kind, it.Basis, it.Assignees = items.Todo, items.SelfAssigned, []items.Person{meP}
		}, task.CategoryReady},
	} {
		r := newMergeRig(t)
		it := owed(askThread, "s:ask")
		c.mod(&it)
		r.items.byUnit[askThread] = []items.Item{it}
		r.sync(t, askThread)
		r.clock.t = t0.Add(time.Hour)
		if _, err := r.svc.Do(ctx, askTaskID, dismiss); err != nil {
			t.Fatal(err)
		}
		id, found, err := r.svc.ReopenOwn(ctx, askThread)
		if err != nil || !found || id != askTaskID {
			t.Fatalf("%s: reopen %s %v %v", name, id, found, err)
		}
		if e := r.task(t, askTaskID); e.Category != c.want || !e.Changed {
			t.Errorf("%s: the conversation's task %+v", name, e)
		}
	}
}

func TestAGateOnAPullRequestIDismissedLeavesItsTaskDropped(t *testing.T) {
	ctx := context.Background()
	r := newMergeRig(t)
	r.items.byUnit[prUnit] = []items.Item{prItem("gh:review")}
	r.sync(t, prUnit)
	r.clock.t = t0.Add(time.Hour)
	if _, err := r.svc.Do(ctx, prTaskID, coretasks.Request{Verb: task.VerbDismiss, Actor: task.ActorPerson, Source: "cockpit"}); err != nil {
		t.Fatal(err)
	}
	id, found, err := r.svc.ReopenOwn(ctx, prUnit)
	if err != nil || !found || id != prTaskID {
		t.Fatalf("reopen %s %v %v", id, found, err)
	}
	if e := r.task(t, prTaskID); e.Category != task.CategoryDropped {
		t.Fatalf("the pull request's task %+v", e)
	}
}
