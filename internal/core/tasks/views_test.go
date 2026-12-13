package tasks_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/core/tasks/taskstest"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

func pageIDs(es []task.Task) []task.ID {
	out := []task.ID{}
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

// TestTasksSincePagesAView checks that a paged view's page since a position lists the tasks written after it
// that are in the view and orders the view without those written that are not, and that a view reading more
// than a task's own fields is served whole.
func TestTasksSincePagesAView(t *testing.T) {
	ctx := context.Background()
	r := newRig()
	r.lens.add(testView{coretasks.ViewSpec{ID: "owed", Over: task.OverTasks}, func(e task.Task) bool { return e.Category == task.CategoryReady }})
	r.put(t, task.Task{ID: "a", State: "inbox", Category: task.CategoryInbox})
	r.put(t, task.Task{ID: "b", State: "inbox", Category: task.CategoryInbox, Created: t0.Add(time.Second), Updated: t0})
	r.put(t, task.Task{ID: "c", State: "next", Category: task.CategoryReady})
	first, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{}, nil)
	if err != nil || !first.Full || !slices.Equal(pageIDs(first.Tasks), []task.ID{"a", "b"}) || first.Counters.Views["inbox"] != 2 {
		t.Fatalf("first page %+v %v", first, err)
	}
	owed, err := r.svc.TasksSince(ctx, task.Query{View: "owed"}, coretasks.Since{}, nil)
	if err != nil || !slices.Equal(pageIDs(owed.Tasks), []task.ID{"c"}) {
		t.Fatalf("owed %+v %v", owed, err)
	}
	if _, err := r.svc.Do(ctx, "b", coretasks.Request{Actor: task.ActorPerson, Verb: task.VerbNext}); err != nil {
		t.Fatal(err)
	}
	a := r.task(t, "a")
	a.Title, a.Updated = "a2", t0.Add(time.Minute)
	if err := r.store.Apply(ctx, []task.Change{{Op: task.OpUpdate, Task: a}}); err != nil {
		t.Fatal(err)
	}
	page, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{Epoch: first.Epoch, Rev: first.Rev}, nil)
	if err != nil || page.Full || !slices.Equal(pageIDs(page.Tasks), []task.ID{"a"}) || page.Tasks[0].Title != "a2" ||
		!slices.Equal(page.Order, []task.ID{"a"}) || !slices.Equal(page.Removed, []task.ID{"b"}) || page.Rev <= first.Rev || page.Counters.Views["inbox"] != 1 {
		t.Fatalf("inbox since %+v %v", page, err)
	}
	again, err := r.svc.TasksSince(ctx, task.Query{View: "owed"}, coretasks.Since{Epoch: owed.Epoch, Rev: owed.Rev}, nil)
	if err != nil || !again.Full || !slices.Equal(pageIDs(again.Tasks), []task.ID{"c", "b"}) {
		t.Fatalf("a view served whole: %+v %v", again, err)
	}
	if p, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{Epoch: "other", Rev: page.Rev}, nil); err != nil || !p.Full || !slices.Equal(pageIDs(p.Tasks), []task.ID{"a"}) {
		t.Fatalf("another epoch %+v %v", p, err)
	}
}

// TestTasksSinceResendsTheTasksHoldingAMovedUnit checks that a paged view's page since a position also lists
// the tasks holding a unit the caller names, as their own or an item's, but those out of the view.
func TestTasksSinceResendsTheTasksHoldingAMovedUnit(t *testing.T) {
	ctx := context.Background()
	r := newRig()
	pr, thread := unit.Unit{Provider: unit.GitHub, Key: "acme/api#12"}, unit.Unit{Provider: "slack", Key: "T1/C1/1"}
	r.put(t, task.Task{ID: "a", State: "inbox", Category: task.CategoryInbox, Units: []unit.Unit{pr}})
	r.put(t, task.Task{ID: "b", State: "inbox", Category: task.CategoryInbox, Items: []task.ItemRef{{Unit: thread, Item: "i1"}}})
	r.put(t, task.Task{ID: "c", State: "next", Category: task.CategoryReady, Units: []unit.Unit{pr}})
	r.put(t, task.Task{ID: "d", State: "inbox", Category: task.CategoryInbox})
	first, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	since := coretasks.Since{Epoch: first.Epoch, Rev: first.Rev}
	page, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, since, []unit.Unit{pr, thread, task.UnitOf("d")})
	if err != nil || page.Full || !slices.Equal(pageIDs(page.Tasks), []task.ID{"a", "b", "d"}) || !slices.Equal(page.Order, []task.ID{"a", "b", "d"}) ||
		!slices.Equal(page.Removed, []task.ID{"c"}) {
		t.Fatalf("the page since naming the units: %+v %v", page, err)
	}
	if page, err := r.svc.TasksSince(ctx, task.Query{View: "inbox"}, since, nil); err != nil || len(page.Tasks) != 0 || !slices.Equal(page.Order, []task.ID{"a", "b", "d"}) {
		t.Fatalf("the page since naming none: %+v %v", page, err)
	}
}

// TestTasksSinceOrdersASortedPagedView checks that a paged view's page since a position carries the view's
// order, its tasks as a whole read lists them, so a client that places the tasks it holds by it keeps the view's
// sort across a task whose due moves, one that comes in and one that leaves.
func TestTasksSinceOrdersASortedPagedView(t *testing.T) {
	ctx := context.Background()
	r := newRig()
	byDue := func(_ context.Context, view string, ts []task.Task) error {
		if view == "inbox" {
			slices.SortStableFunc(ts, func(a, b task.Task) int {
				x, y := a.Prop("due").Time, b.Prop("due").Time
				if x.IsZero() != y.IsZero() {
					return btoi(x.IsZero()) - btoi(y.IsZero())
				}
				return x.Compare(y)
			})
		}
		return nil
	}
	svc := coretasks.New(coretasks.Deps{Store: r.store, Items: r.items, Facts: r.facts, Me: me, Clock: r.clock, States: taskstest.BundledStates,
		Authority: taskstest.BundledStates.Authority, Wakes: r.wakes, Views: r.lens.Views, ViewEval: r.lens.Eval, ViewSort: byDue})
	dated := func(id task.ID, created time.Duration, due time.Duration) task.Task {
		e := task.Task{ID: id, State: "inbox", Category: task.CategoryInbox, Created: t0.Add(created), Updated: t0.Add(created), Props: task.Props{}}
		if due > 0 {
			e.Props["due"] = task.Value{Time: t0.Add(due)}
		}
		return e
	}
	r.put(t, dated("a", 0, 0))
	r.put(t, dated("b", time.Second, 48*time.Hour))
	r.put(t, dated("c", 2*time.Second, 24*time.Hour))
	first, err := svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{}, nil)
	if err != nil || !first.Full || !slices.Equal(pageIDs(first.Tasks), []task.ID{"c", "b", "a"}) {
		t.Fatalf("first page %v %v", pageIDs(first.Tasks), err)
	}
	b := r.task(t, "b")
	b.Props = task.Props{"due": task.Value{Time: t0.Add(12 * time.Hour)}}
	b.Updated = t0.Add(time.Minute)
	if err := r.store.Apply(ctx, []task.Change{{Op: task.OpUpdate, Task: b}}); err != nil {
		t.Fatal(err)
	}
	r.put(t, dated("d", 3*time.Second, 36*time.Hour))
	if _, err := svc.Do(ctx, "c", coretasks.Request{Actor: task.ActorPerson, Verb: task.VerbNext}); err != nil {
		t.Fatal(err)
	}
	page, err := svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{Epoch: first.Epoch, Rev: first.Rev}, nil)
	if err != nil || page.Full || !slices.Equal(pageIDs(page.Tasks), []task.ID{"b", "d"}) || !slices.Equal(page.Order, []task.ID{"b", "d", "a"}) ||
		!slices.Equal(page.Removed, []task.ID{"c"}) {
		t.Fatalf("the page since: tasks %v order %v full %v %v", pageIDs(page.Tasks), page.Order, page.Full, err)
	}
	whole, err := svc.TasksSince(ctx, task.Query{View: "inbox"}, coretasks.Since{}, nil)
	if err != nil || !slices.Equal(pageIDs(whole.Tasks), page.Order) {
		t.Fatalf("a whole read lists %v, the page's order %v %v", pageIDs(whole.Tasks), page.Order, err)
	}
}

// readCounted counts the reads of the stored tasks.
type readCounted struct {
	coretasks.Store
	reads int
}

func (s *readCounted) Tasks(ctx context.Context, q task.Query) ([]task.Task, error) {
	s.reads++
	return s.Store.Tasks(ctx, q)
}

// TestASnapshotHoldsAndCountsFromOneRead checks that the units the stored tasks hold and the counters over
// them come from one read of the store.
func TestASnapshotHoldsAndCountsFromOneRead(t *testing.T) {
	ctx := context.Background()
	r := newRig()
	pr, thread := unit.Unit{Provider: unit.GitHub, Key: "acme/api#12"}, unit.Unit{Provider: "slack", Key: "T1/C1/1"}
	r.put(t, task.Task{ID: "a", State: "inbox", Category: task.CategoryInbox, Units: []unit.Unit{pr}})
	r.put(t, task.Task{ID: "b", State: "inbox", Category: task.CategoryInbox, Items: []task.ItemRef{{Unit: thread, Item: "i1"}}})
	r.put(t, task.Task{ID: "c", State: "next", Category: task.CategoryReady})
	store := &readCounted{Store: r.store}
	svc := coretasks.New(coretasks.Deps{Store: store, Items: r.items, Facts: r.facts, Me: me, Clock: r.clock, States: taskstest.BundledStates,
		Authority: taskstest.BundledStates.Authority, Wakes: r.wakes, Views: r.lens.Views, ViewEval: r.lens.Eval})
	snap, err := svc.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if held := snap.Held([]unit.Unit{thread, {Provider: "slack", Key: "T1/C1/2"}, pr}); !slices.Equal(held, []unit.Unit{thread, pr}) {
		t.Fatalf("held %v", held)
	}
	c, err := snap.Counts(ctx, "")
	if err != nil || c.Views["inbox"] != 2 {
		t.Fatalf("counters %+v %v", c, err)
	}
	if store.reads != 1 {
		t.Fatalf("%d reads of the stored tasks, want 1", store.reads)
	}
}

// TestATimeVaryingViewRepagesWhenTheClockMovesATask checks that a view whose predicate reads the time, served
// Full, lists a task the clock moved into it with no write.
func TestATimeVaryingViewRepagesWhenTheClockMovesATask(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		store := taskstest.New()
		lens := newTestLens()
		start := time.Now()
		lens.add(testView{coretasks.ViewSpec{ID: "overdue", Over: task.OverTasks},
			func(e task.Task) bool { return e.Open() && time.Now().After(e.Created.Add(time.Hour)) }})
		svc := coretasks.New(coretasks.Deps{Store: store, States: taskstest.BundledStates, Clock: realClock{}, Views: lens.Views, ViewEval: lens.Eval})
		e := task.Task{ID: "t-late", State: "next", Category: task.CategoryReady, Origin: task.OriginUser, Created: start, Updated: start}
		if err := store.Apply(ctx, []task.Change{{Op: task.OpCreate, Task: e}}); err != nil {
			t.Fatal(err)
		}
		first, err := svc.TasksSince(ctx, task.Query{View: "overdue"}, coretasks.Since{}, nil)
		if err != nil || len(first.Tasks) != 0 {
			t.Fatalf("first page %+v %v", first, err)
		}
		time.Sleep(time.Hour + time.Second)
		synctest.Wait()
		page, err := svc.TasksSince(ctx, task.Query{View: "overdue"}, coretasks.Since{Epoch: first.Epoch, Rev: first.Rev}, nil)
		if err != nil || page.Rev != first.Rev || !page.Full || !slices.Equal(pageIDs(page.Tasks), []task.ID{"t-late"}) || page.Counters.Views["overdue"] != 1 {
			t.Fatalf("after an hour with no write: %+v %v", page, err)
		}
	})
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// TestSequentialProjectShowsItsFirstAction checks that a view's sort runs over the base order, which keeps a
// parent's children in sibling order wherever their creation puts them.
func TestSequentialProjectShowsItsFirstAction(t *testing.T) {
	ctx := context.Background()
	r := newProjectRig()
	r.project(t, "p", func(e *task.Task) { e.Sequential = true })
	for i, a := range []struct {
		id  task.ID
		pos int
	}{{"a3", 3}, {"a1", 1}, {"a2", 2}} {
		at := t0.Add(time.Duration(i+1) * time.Minute)
		r.put(t, task.Task{ID: a.id, State: "next", Category: task.CategoryReady, Parent: "p", Position: a.pos, Origin: task.OriginUser, Created: at, Updated: at})
	}
	r.put(t, task.Task{ID: "x", State: "next", Category: task.CategoryReady, Created: t0.Add(90 * time.Second), Updated: t0})
	first := func(ts []task.Task) task.ID {
		for _, e := range ts {
			if e.Parent == "p" {
				return e.ID
			}
		}
		return ""
	}
	sorted := coretasks.New(coretasks.Deps{Store: r.store, States: taskstest.BundledStates, Clock: r.clock, Views: r.lens.Views, ViewEval: r.lens.Eval,
		ViewSort: func(_ context.Context, _ string, ts []task.Task) error {
			slices.SortStableFunc(ts, func(a, b task.Task) int {
				return btoi(first(ts) == b.ID) - btoi(first(ts) == a.ID)
			})
			return nil
		}})
	got, err := sorted.Tasks(ctx, task.Query{View: "ready"})
	if err != nil || !slices.Equal(pageIDs(got), []task.ID{"a1", "p", "x", "a2", "a3"}) {
		t.Fatalf("ready %v %v", pageIDs(got), err)
	}
	r.do(t, "a1", task.VerbDone, nil)
	if got, err = sorted.Tasks(ctx, task.Query{View: "ready"}); err != nil || pageIDs(got)[0] != "a2" {
		t.Fatalf("after a1 is done: %v %v", pageIDs(got), err)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestAKindsOwnDismissAndDoneBindByHandler checks that a kind's handler binds by the handler the profile gives
// a verb, never by the verb's name: a draft's drop runs on dismiss, and one registered under the name
// "dismiss" runs on nothing.
func TestAKindsOwnDismissAndDoneBindByHandler(t *testing.T) {
	ctx := context.Background()
	r := newRig()
	var ran []string
	run := func(name string) coretasks.VerbHandler {
		return func(_ context.Context, e task.Task, req coretasks.Request) (coretasks.Result, error) {
			ran = append(ran, name+" "+string(req.Verb))
			return coretasks.Result{Task: e}, nil
		}
	}
	r.svc.Register(task.OriginDraft, coretasks.HandlerDrop, run("drop"))
	r.svc.Register(task.OriginDraft, coretasks.HandlerFinish, run("finish"))
	r.svc.Register(task.OriginDraft, "dismiss", run("by name"))
	r.svc.RegisterView(task.OverGates, "draft:", outbox{drafts: []task.Task{{ID: "draft:1", Origin: task.OriginDraft}}})
	for _, v := range []task.Verb{task.VerbDismiss, task.VerbDone} {
		if _, err := r.svc.Do(ctx, "draft:1", coretasks.Request{Actor: task.ActorPerson, Verb: v}); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
	if want := []string{"drop dismiss", "finish done"}; !slices.Equal(ran, want) {
		t.Fatalf("ran %v, want %v", ran, want)
	}
}

// A sweep's pass holds only the open tasks, so a Snapshot taken under it reads every stored task anew, done ones
// included, as it promises.
func TestASnapshotUnderAPartialPassHoldsTheDoneTasks(t *testing.T) {
	r := newRig()
	r.put(t, task.Task{ID: "a", State: "inbox", Category: task.CategoryInbox})
	r.put(t, task.Task{ID: "d", State: "done", Category: task.CategoryDone})
	open, err := r.store.Tasks(context.Background(), task.Query{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := coretasks.WithPass(context.Background(), &coretasks.Pass{Tasks: open})
	snap, err := r.svc.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := coretasks.PassOf(snap.Within(context.Background()))
	if _, ok := pass.Task("d"); !ok {
		t.Fatalf("the snapshot holds %v, want the done task too", pageIDs(pass.Tasks))
	}
	stored, err := r.svc.Stored(ctx, []task.ID{"a", "d"})
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored %v, %v; want the done task too", stored, err)
	}
}
