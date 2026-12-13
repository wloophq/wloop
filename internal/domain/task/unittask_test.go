package task_test

import (
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

var (
	sameChannel = unit.Unit{Provider: "slack", Key: "T1/C1/3.3"}
	segA        = unit.Unit{Provider: "slack", Key: "T1/D9/seg/a1"}
	segB        = unit.Unit{Provider: "slack", Key: "T1/D9/seg/b2"}
	threadTask  = task.DerivedID(askThread, askThread.String())
)

// perItem is the bundled profile with no provider whose items share their unit's task.
type perItem struct{ bundledStates }

func (perItem) UnitTask(unit.ProviderID) bool { return false }

func createdAt(at time.Time) func(*items.Item) { return func(it *items.Item) { it.CreatedAt = at } }

func resolvedAt(at time.Time) func(*items.Item) {
	return func(it *items.Item) { it.State, it.UpdatedAt = "resolved", at }
}

// perItemTask is the task one Slack item opened before a conversation was one task.
func perItemTask(u unit.Unit, id string, created time.Time) task.Task {
	return task.Task{ID: task.DerivedID(u, id), State: "inbox", Category: task.CategoryInbox, Title: "do " + id, Units: []unit.Unit{u},
		Items: []task.ItemRef{ref(u, id)}, Origin: task.OriginDerived, Created: created, Updated: created, OpenChanged: created}
}

func openOf(es []task.Task) []task.Task {
	return slices.DeleteFunc(slices.Clone(es), func(e task.Task) bool { return !e.Open() })
}

func TestASlackConversationWithTwoAsksOfMeIsOneTaskHoldingBoth(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2", createdAt(now.Add(-time.Minute)))}
	e := only(t, reconcile(t, onUnit(askThread), its, nil, now))
	if e.ID != threadTask || e.Category != task.CategoryInbox || !slices.Equal(e.Items, []task.ItemRef{ref(askThread, "s1"), ref(askThread, "s2")}) {
		t.Fatalf("task %+v", e)
	}
	if e.Title != "do s1 (+1 more)" {
		t.Errorf("title %q, want the oldest ask's and how many more", e.Title)
	}
	if cs := reconciled(t, onUnit(askThread), its, me, []task.Task{e}, bundled, now.Add(time.Minute)); len(cs) != 0 {
		t.Fatalf("a second sync changed %+v", cs)
	}
}

func TestAConversationsTaskStaysOpenWhileAnAskWaitsAndClosesWithTheLast(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2", createdAt(now.Add(-time.Minute)))}
	es := reconcile(t, onUnit(askThread, followed), its, nil, now)
	its[0] = slackItem(askThread, "s1", resolvedAt(now.Add(time.Minute)))
	es = reconcile(t, onUnit(askThread, followed), its, es, now.Add(2*time.Minute))
	e := only(t, es)
	if !e.Open() || !slices.Equal(e.Items, []task.ItemRef{ref(askThread, "s2")}) || !slices.Equal(e.Resolved, []task.ItemRef{ref(askThread, "s1")}) {
		t.Fatalf("one ask still waits: %+v", e)
	}
	if e.Title != "do s2" {
		t.Errorf("title %q, want the ask left", e.Title)
	}
	its[1] = slackItem(askThread, "s2", resolvedAt(now.Add(3*time.Minute)))
	e = only(t, reconcile(t, onUnit(askThread, followed), its, es, now.Add(4*time.Minute)))
	if e.Category != task.CategoryDone || len(e.Items) != 0 || len(e.Resolved) != 2 {
		t.Fatalf("the last ask resolved: %+v", e)
	}
}

func TestAnAskThatNoLongerWaitsOnMeClosesTheConversationsTask(t *testing.T) {
	es := reconcile(t, onUnit(askThread, followed), []items.Item{slackItem(askThread, "s1")}, nil, now)
	handedOn := slackItem(askThread, "s1", func(it *items.Item) { it.WaitingOn = []items.Person{bob} })
	e := only(t, reconcile(t, onUnit(askThread, followed), []items.Item{handedOn}, es, now.Add(time.Hour)))
	if e.Category != task.CategoryDone || len(e.Items) != 0 {
		t.Fatalf("the ask now waits on Bob: %+v", e)
	}
}

func TestAThreadInAChannelIDoNotFollowKeepsItsTask(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}
	es := reconcile(t, onUnit(askThread, unfollowed), its, nil, now)
	its[0] = slackItem(askThread, "s1", resolvedAt(now.Add(time.Minute)))
	if e := only(t, reconcile(t, onUnit(askThread, unfollowed), its, es, now.Add(time.Minute))); !e.Open() {
		t.Fatalf("an ask still waits in a channel I do not follow: %+v", e)
	}
	its[1] = slackItem(askThread, "s2", resolvedAt(now.Add(2*time.Minute)))
	es = reconcile(t, onUnit(askThread, unfollowed), its, es, now.Add(2*time.Minute))
	e := only(t, es)
	if e.Category != task.CategoryDone || !e.Prop(task.PropUnfollowed).Time.IsZero() {
		t.Fatalf("its asks resolved: %+v, want done, never dropped as unfollowed", e)
	}
	its = append(its, slackItem(askThread, "s3", createdAt(now.Add(3*time.Minute))))
	e = only(t, reconcile(t, onUnit(askThread, unfollowed), its, es, now.Add(3*time.Minute)))
	if e.ID != threadTask || e.Category != task.CategoryInbox || !e.Changed || !slices.Equal(e.Items, []task.ItemRef{ref(askThread, "s3")}) {
		t.Fatalf("a new ask of me in the thread: %+v", e)
	}
}

func TestADoneConversationComesBackInTheCategoryItsNewAsksStartIn(t *testing.T) {
	es := reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1")}, nil, now)
	done := only(t, reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1", resolvedAt(now.Add(time.Minute)))}, es, now.Add(time.Minute)))
	if done.Category != task.CategoryDone {
		t.Fatalf("its ask resolved: %+v", done)
	}
	done.Changed = false
	for name, c := range map[string]struct {
		mod  func(*items.Item)
		want task.Category
	}{
		"an ask I have not accepted": {func(*items.Item) {}, task.CategoryInbox},
		"an ask I accepted":          {accepted, task.CategoryReady},
	} {
		its := []items.Item{slackItem(askThread, "s1", resolvedAt(now.Add(time.Minute))), slackItem(askThread, "s2", c.mod)}
		e := only(t, reconcile(t, onUnit(askThread), its, []task.Task{done}, now.Add(time.Hour)))
		if e.Category != c.want || !e.Changed || !slices.Equal(e.Items, []task.ItemRef{ref(askThread, "s2")}) {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestASomedayConversationComesBackToTheInboxOnANewAsk(t *testing.T) {
	someday := only(t, reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1")}, nil, now))
	someday.State, someday.Category, someday.Changed = "someday", task.CategoryDeferred, false
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}
	e := only(t, reconcile(t, onUnit(askThread), its, []task.Task{someday}, now.Add(time.Hour)))
	if e.Category != task.CategoryInbox || !e.Changed || len(e.Items) != 2 {
		t.Fatalf("a new ask in a conversation I put off: %+v", e)
	}
	scheduled := someday
	scheduled.State, scheduled.Asleep = "scheduled", true
	e = only(t, reconcile(t, onUnit(askThread), its, []task.Task{scheduled}, now.Add(time.Hour)))
	if e.State != "scheduled" || !e.Changed {
		t.Fatalf("a new ask in a conversation I scheduled: %+v", e)
	}
}

func TestEachThreadAndDirectMessageSegmentIsItsOwnTask(t *testing.T) {
	var es []task.Task
	for _, u := range []unit.Unit{askThread, sameChannel, segA, segB} {
		es = reconcile(t, onUnit(u), []items.Item{slackItem(u, "s1"), slackItem(u, "s2")}, es, now)
	}
	if len(es) != 4 {
		t.Fatalf("%d tasks, want one per thread and segment: %+v", len(es), es)
	}
	for _, e := range es {
		if len(e.Items) != 2 || len(e.Units) != 1 || e.Items[0].Unit != e.Units[0] || e.ID != task.DerivedID(e.Units[0], e.Units[0].String()) {
			t.Errorf("task %+v", e)
		}
	}
}

func TestPerItemTasksOfAConversationFoldIntoTheOldestOnSync(t *testing.T) {
	older, newer := perItemTask(askThread, "s1", now.Add(-3*time.Hour)), perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}
	es := reconcile(t, onUnit(askThread), its, []task.Task{newer, older}, now)
	open := only(t, openOf(es))
	if open.ID != older.ID || !slices.Equal(open.Items, []task.ItemRef{ref(askThread, "s1"), ref(askThread, "s2")}) {
		t.Fatalf("the oldest task takes every ask: %+v", es)
	}
	gone := es[slices.IndexFunc(es, func(e task.Task) bool { return e.ID == newer.ID })]
	if gone.Category != task.CategoryDone || len(gone.Items)+len(gone.Resolved) != 0 {
		t.Fatalf("the task that gave its ask away: %+v", gone)
	}
	if cs := reconciled(t, onUnit(askThread), its, me, es, bundled, now.Add(time.Minute)); len(cs) != 0 {
		t.Fatalf("a second sync changed %+v", cs)
	}
}

func TestATaskIShapedTakesTheConversationsAsksAndKeepsItsState(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}
	older := perItemTask(askThread, "s1", now.Add(-3*time.Hour))
	clarified := perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	clarified.State, clarified.Category = "next", task.CategoryReady
	snoozed := perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	snoozed.Asleep = true
	merged := survivor(clarified.ID, "t-00000000000000m1", []unit.Unit{askThread, pr}, []task.ItemRef{ref(askThread, "s2"), ref(pr, "gh:review")}, nil)
	for name, shaped := range map[string]task.Task{"clarified": clarified, "snoozed": snoozed, "merged": merged} {
		es := reconcile(t, onUnit(askThread), its, []task.Task{older, shaped}, now)
		open := only(t, openOf(es))
		if open.ID != shaped.ID || open.State != shaped.State || open.Asleep != shaped.Asleep || !slices.Contains(open.Items, ref(askThread, "s1")) ||
			!slices.Contains(open.Items, ref(askThread, "s2")) {
			t.Errorf("%s: %+v", name, es)
		}
	}
}

func TestATaskIDroppedKeepsItsAskWhenTheConversationFolds(t *testing.T) {
	dropped := perItemTask(askThread, "s1", now.Add(-3*time.Hour))
	dropped.State, dropped.Category = "trash", task.CategoryDropped
	open := perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	cs := reconciled(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}, me, []task.Task{dropped, open}, bundled, now)
	if len(cs) != 0 {
		t.Fatalf("the ask I threw away came back: %+v", cs)
	}
}

func TestATaskIMergedKeepsItsAskWhenTheConversationFolds(t *testing.T) {
	older := perItemTask(askThread, "s2", now.Add(-3*time.Hour))
	older.State, older.Category = "next", task.CategoryReady
	merged := survivor(task.DerivedID(askThread, "s1"), "t-00000000000000m1", []unit.Unit{askThread, pr}, []task.ItemRef{ref(askThread, "s1"), ref(pr, "gh:review")}, nil)
	merged.Created = now.Add(-time.Hour)
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2"), slackItem(askThread, "s3")}
	cs := reconciled(t, onUnit(askThread), its, me, []task.Task{older, merged}, bundled, now)
	if len(cs) != 1 || cs[0].Task.ID != older.ID || !slices.Equal(cs[0].Task.Items, []task.ItemRef{ref(askThread, "s2"), ref(askThread, "s3")}) {
		t.Fatalf("changes %+v, want only the new ask on the older task and the merged task left as it is", cs)
	}
}

func TestAProjectKeepsItsAskWhenTheConversationFolds(t *testing.T) {
	older := perItemTask(askThread, "s2", now.Add(-3*time.Hour))
	project := perItemTask(askThread, "s1", now.Add(-2*time.Hour))
	project.State, project.Category = "next", task.CategoryReady
	project.SetProp(task.PropKind, task.Value{Text: task.KindProject}, task.WriterPerson, now.Add(-time.Hour))
	older.State, older.Category = "next", task.CategoryReady
	cs := reconciled(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}, me, []task.Task{older, project}, bundled, now)
	if len(cs) != 0 {
		t.Fatalf("a project gave its ask away: %+v", cs)
	}
}

func TestAFoldSaysWhichTaskTookTheLosersAsks(t *testing.T) {
	older, newer := perItemTask(askThread, "s1", now.Add(-3*time.Hour)), perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	cs := reconciled(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}, me, []task.Task{older, newer}, bundled, now)
	i := slices.IndexFunc(cs, func(c task.Change) bool { return c.Task.ID == newer.ID })
	if i < 0 || cs[i].Op != task.OpResolve || cs[i].Into != older.ID {
		t.Fatalf("changes %+v", cs)
	}
	if j := slices.IndexFunc(cs, func(c task.Change) bool { return c.Task.ID == older.ID }); j < 0 || cs[j].Into != "" {
		t.Fatalf("the task that took the asks: %+v", cs)
	}
}

func TestANewAskOfAConversationGoesToTheTaskHoldingItsOthers(t *testing.T) {
	done := perItemTask(askThread, "s1", now.Add(-3*time.Hour))
	done.State, done.Category, done.Items, done.Resolved = "done", task.CategoryDone, nil, []task.ItemRef{ref(askThread, "s1")}
	open := perItemTask(askThread, "s2", now.Add(-2*time.Hour))
	its := []items.Item{slackItem(askThread, "s1", resolved), slackItem(askThread, "s2"), slackItem(askThread, "s3")}
	cs := reconciled(t, onUnit(askThread), its, me, []task.Task{done, open}, bundled, now)
	if len(cs) != 1 || cs[0].Task.ID != open.ID || !slices.Equal(cs[0].Task.Items, []task.ItemRef{ref(askThread, "s2"), ref(askThread, "s3")}) {
		t.Fatalf("changes %+v", cs)
	}
}

func TestAProfileThatGroupsNoProviderKeepsOneTaskPerSlackAsk(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}
	es := apply(nil, reconciled(t, onUnit(askThread, unfollowed), its, me, nil, perItem{}, now))
	if len(es) != 2 || es[0].ID != task.DerivedID(askThread, "s1") || es[1].ID != task.DerivedID(askThread, "s2") {
		t.Fatalf("tasks %+v", es)
	}
}

// dismissed is e as the user dropped it at.
func dismissed(e task.Task, at time.Time) task.Task {
	e.State, e.Category, e.Changed, e.Updated, e.OpenChanged = "trash", task.CategoryDropped, false, at, at
	return e
}

func TestADroppedConversationComesBackToTheInboxOnANewAsk(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1")}
	dropped := dismissed(only(t, reconcile(t, onUnit(askThread), its, nil, now)), now.Add(time.Hour))
	if cs := reconciled(t, onUnit(askThread), its, me, []task.Task{dropped}, bundled, now.Add(2*time.Hour)); len(cs) != 0 {
		t.Fatalf("a re-extraction of the ask I dismissed: %+v", cs)
	}
	its = append(its, slackItem(askThread, "s2", createdAt(now.Add(90*time.Minute))))
	cs := reconciled(t, onUnit(askThread), its, me, []task.Task{dropped}, bundled, now.Add(2*time.Hour))
	if len(cs) != 1 || cs[0].Why != "its unit asks something new of you" {
		t.Fatalf("changes %+v", cs)
	}
	e := cs[0].Task
	if e.ID != dropped.ID || e.Category != task.CategoryInbox || !e.Changed || !slices.Equal(e.Items, []task.ItemRef{ref(askThread, "s1"), ref(askThread, "s2")}) {
		t.Fatalf("task %+v", e)
	}
}

func TestADroppedConversationComesBackWhenAnAskItHeldAsksAgain(t *testing.T) {
	for name, settled := range map[string]func(*items.Item){
		"answered, then asked again": func(it *items.Item) { it.WaitingOn, it.UpdatedAt = []items.Person{ana}, now.Add(90*time.Minute) },
		"resolved, then reopened":    resolvedAt(now.Add(90 * time.Minute)),
	} {
		its := []items.Item{slackItem(askThread, "s1")}
		dropped := dismissed(only(t, reconcile(t, onUnit(askThread), its, nil, now)), now.Add(time.Hour))
		es := reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1", settled)}, []task.Task{dropped}, now.Add(2*time.Hour))
		if e := only(t, es); e.Category != task.CategoryDropped || len(e.Items) != 0 {
			t.Fatalf("%s: the ask I dismissed stopped waiting on me: %+v", name, e)
		}
		again := slackItem(askThread, "s1", func(it *items.Item) { it.UpdatedAt = now.Add(3 * time.Hour) })
		if e := only(t, reconcile(t, onUnit(askThread), []items.Item{again}, es, now.Add(3*time.Hour))); e.Category != task.CategoryInbox || !e.Changed {
			t.Errorf("%s: the ask I dismissed asks me again: %+v", name, e)
		}
	}
}

func TestADroppedConversationComesBackReadyForWorkITookOn(t *testing.T) {
	dropped := dismissed(only(t, reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1")}, nil, now)), now.Add(time.Hour))
	its := []items.Item{slackItem(askThread, "s1", resolved), slackItem(askThread, "s2", accepted, createdAt(now.Add(90*time.Minute)))}
	if e := only(t, reconcile(t, onUnit(askThread), its, []task.Task{dropped}, now.Add(2*time.Hour))); e.Category != task.CategoryReady || !e.Changed {
		t.Fatalf("a commitment I made in a conversation I dismissed: %+v", e)
	}
}

func TestADroppedConversationStaysDroppedWhenTheProfileKeepsItSo(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1")}
	dropped := dismissed(only(t, reconcile(t, onUnit(askThread), its, nil, now)), now.Add(time.Hour))
	its = append(its, slackItem(askThread, "s2"))
	e := only(t, apply([]task.Task{dropped}, reconciled(t, onUnit(askThread), its, me, []task.Task{dropped}, keepsDropped{}, now.Add(2*time.Hour))))
	if e.Category != task.CategoryDropped || len(e.Items) != 2 {
		t.Fatalf("a new ask on a profile that keeps dropped tasks dropped: %+v", e)
	}
}

func TestADroppedPullRequestTaskStaysDroppedOnANewAsk(t *testing.T) {
	dropped := dismissed(only(t, reconcile(t, facts(followed), []items.Item{item("gh:attention", keyed)}, nil, now)), now.Add(time.Hour))
	its := []items.Item{item("gh:attention", keyed, resolved), item("gh:review", keyed, createdAt(now.Add(90*time.Minute)))}
	e := only(t, reconcile(t, facts(followed), its, []task.Task{dropped}, now.Add(2*time.Hour)))
	if e.Category != task.CategoryDropped || !slices.Contains(e.Items, ref(pr, "gh:review")) {
		t.Fatalf("a new ask on a pull request I dismissed: %+v", e)
	}
}

// keepsDropped is the bundled profile with no provider whose dropped unit task comes back.
type keepsDropped struct{ bundledStates }

func (keepsDropped) ReopensDropped(unit.ProviderID) bool { return false }

// prTask is a task holding item id of the pull request, as an older release could leave two of them.
func prTask(id string, state task.State, c task.Category, created time.Time) task.Task {
	return task.Task{ID: task.DerivedID(pr, id), State: state, Category: c, Title: "do " + id, Units: []unit.Unit{pr},
		Items: []task.ItemRef{ref(pr, id)}, Origin: task.OriginDerived, Created: created, Updated: created, OpenChanged: created}
}

func TestAPullRequestTaskWithSeveralAsksKeepsItsFirstAsksTitle(t *testing.T) {
	its := []items.Item{item("gh:review", keyed), item("gh:fix", keyed, createdAt(now.Add(-2*time.Hour)))}
	e := only(t, reconcile(t, facts(followed), its, nil, now))
	if e.Title != "do gh:review" {
		t.Fatalf("title %q", e.Title)
	}
	e.Title = "Review acme/api#7"
	e = only(t, reconcile(t, facts(followed), append(its, item("gh:merge", keyed)), []task.Task{e}, now.Add(time.Hour)))
	if e.Title != "Review acme/api#7" {
		t.Fatalf("title %q after a third ask", e.Title)
	}
}

func TestAPullRequestsItemsGoToTheTaskHoldingItsFirstItem(t *testing.T) {
	first := prTask("gh:a", "inbox", task.CategoryInbox, now.Add(-time.Hour))
	shaped := prTask("gh:b", "next", task.CategoryReady, now.Add(-3*time.Hour))
	es := reconcile(t, facts(followed), []items.Item{item("gh:a", keyed), item("gh:b", keyed)}, []task.Task{shaped, first}, now)
	got := map[task.ID]task.Task{}
	for _, e := range es {
		got[e.ID] = e
	}
	if e := got[first.ID]; !e.Open() || !slices.Equal(e.Items, []task.ItemRef{ref(pr, "gh:a"), ref(pr, "gh:b")}) {
		t.Fatalf("the task holding the first item: %+v", e)
	}
	if e := got[shaped.ID]; e.Category != task.CategoryDone || len(e.Items) != 0 || !slices.Equal(e.Resolved, []task.ItemRef{ref(pr, "gh:b")}) {
		t.Fatalf("the other: %+v", e)
	}
}

func TestAPullRequestTaskIDroppedGivesItsItemsToTheOpenOne(t *testing.T) {
	dropped := dismissed(prTask("gh:a", "inbox", task.CategoryInbox, now.Add(-3*time.Hour)), now.Add(-2*time.Hour))
	open := prTask("gh:b", "inbox", task.CategoryInbox, now.Add(-time.Hour))
	es := reconcile(t, facts(followed), []items.Item{item("gh:a", keyed), item("gh:b", keyed)}, []task.Task{dropped, open}, now)
	got := map[task.ID]task.Task{}
	for _, e := range es {
		got[e.ID] = e
	}
	if e := got[open.ID]; !slices.Equal(e.Items, []task.ItemRef{ref(pr, "gh:a"), ref(pr, "gh:b")}) {
		t.Fatalf("the open task: %+v", e)
	}
	if e := got[dropped.ID]; e.Category != task.CategoryDropped || len(e.Items) != 0 {
		t.Fatalf("the dropped task: %+v", e)
	}
}
