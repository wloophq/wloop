package task_test

import (
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// opensBy is the bundled profile with its opens rule replaced by rule, recording the facts each call reads.
type opensBy struct {
	bundledStates
	rule func(task.ItemFacts) bool
	read *[]task.ItemFacts
}

func (p opensBy) Opens(f task.ItemFacts) (bool, error) {
	if p.read != nil {
		*p.read = append(*p.read, f)
	}
	return p.rule(f), nil
}

func TestTheProfileReadsTheFactsOfEachOpenItemThatWaitsOnSomeoneElse(t *testing.T) {
	cases := map[string]struct {
		it   items.Item
		f    task.UnitFacts
		have bool
		want task.ItemFacts
	}{
		"requested": {it: item("a", owedBy(ana)), f: facts(),
			want: task.ItemFacts{UnitProvider: "github", Kind: "request", Waits: true, RequestedByMe: true}},
		"assigned alone": {it: item("a", func(it *items.Item) {
			it.Requester, it.Assignees, it.WaitingOn = ana, []items.Person{meP}, []items.Person{bob}
		}),
			f: facts(), want: task.ItemFacts{UnitProvider: "github", Kind: "request", Waits: true, AssignedToMe: true}},
		"assigned beside one who owes it": {it: item("a", func(it *items.Item) {
			it.Requester, it.Assignees, it.WaitingOn = ana, []items.Person{meP, bob}, []items.Person{bob}
		}), f: facts(), want: task.ItemFacts{UnitProvider: "github", Kind: "request", Waits: true}},
		"followed": {it: item("a", func(it *items.Item) { it.Requester, it.WaitingOn = ana, []items.Person{bob} }), f: facts(followed),
			want: task.ItemFacts{UnitProvider: "github", Kind: "request", Waits: true, UnitFollowed: true}},
		"the unit's own key, waiting on nobody": {it: item("gh:follow", keyed, func(it *items.Item) { it.WaitingOn = nil }), f: facts(),
			want: task.ItemFacts{UnitProvider: "github", Kind: "request", UnitKey: true}},
		"held by an open task": {it: slackItem(askThread, "s1", owedBy(ana)), f: onUnit(askThread), have: true,
			want: task.ItemFacts{UnitProvider: "slack", Kind: "request", Waits: true, RequestedByMe: true, Held: true}},
	}
	for name, c := range cases {
		var have []task.Task
		if c.have {
			have = []task.Task{{ID: "t-00000000000000b1", State: "next", Category: task.CategoryReady, Units: []unit.Unit{c.f.Unit},
				Items: []task.ItemRef{ref(c.f.Unit, c.it.ID)}, Origin: task.OriginDerived, Created: now.Add(-time.Hour)}}
		}
		var read []task.ItemFacts
		p := opensBy{rule: func(task.ItemFacts) bool { return false }, read: &read}
		reconciled(t, c.f, []items.Item{c.it}, me, have, p, now)
		if len(read) != 1 || read[0] != c.want {
			t.Errorf("%s: the profile read %+v, want %+v", name, read, c.want)
		}
	}
}

func TestTheProfileIsNotAskedOfAnItemThatWaitsOnMeOrIsClosed(t *testing.T) {
	var read []task.ItemFacts
	p := opensBy{rule: func(task.ItemFacts) bool { return false }, read: &read}
	es := apply(nil, reconciled(t, facts(), []items.Item{item("mine"), item("done", owedBy(ana), resolved)}, me, nil, p, now))
	if len(read) != 0 {
		t.Errorf("the profile was asked of %+v", read)
	}
	if e := only(t, es); e.Category != task.CategoryInbox || e.Items[0].Item != "mine" {
		t.Fatalf("an item that waits on me opens an Inbox task whatever the rule: %+v", e)
	}
}

func TestAnItemTheProfileSaysCallsForNoTaskOpensNone(t *testing.T) {
	never := opensBy{rule: func(task.ItemFacts) bool { return false }}
	if cs := reconciled(t, facts(followed), []items.Item{item("a", owedBy(ana))}, me, nil, never, now); len(cs) != 0 {
		t.Fatalf("an item the profile does not open made %+v", cs)
	}
	always := opensBy{rule: func(task.ItemFacts) bool { return true }}
	between := item("a", func(it *items.Item) { it.Requester, it.WaitingOn = ana, []items.Person{bob} })
	e := only(t, apply(nil, reconciled(t, facts(), []items.Item{between}, me, nil, always, now)))
	if e.Category != task.CategoryReady {
		t.Fatalf("an item the profile opens: %+v", e)
	}
}

func TestAReadyTaskWhoseOpenItemNoLongerCallsForItResolves(t *testing.T) {
	requested := slackItem(askThread, "s1", owedBy(ana))
	es := apply(nil, reconciled(t, onUnit(askThread, followed), []items.Item{requested}, me, nil, opensBy{rule: func(task.ItemFacts) bool { return true }}, now))
	e := only(t, es)
	cs := reconciled(t, onUnit(askThread, followed), []items.Item{requested}, me, es, bundled, now.Add(time.Hour))
	if len(cs) != 1 || cs[0].Op != task.OpResolve || cs[0].Why != "no item calls for it" {
		t.Fatalf("changes %+v", cs)
	}
	if got := cs[0].Task; got.Category != task.CategoryDone || len(got.Items) != 0 || !slices.Equal(got.Resolved, e.Items) {
		t.Fatalf("task %+v", got)
	}
	cs = reconciled(t, onUnit(askThread, followed), []items.Item{slackItem(askThread, "s1", owedBy(ana), resolved)}, me, es, bundled, now.Add(time.Hour))
	if len(cs) != 1 || cs[0].Why != "its items resolved" {
		t.Fatalf("a task whose items resolved: %+v", cs)
	}
}

func TestASlackItemWaitingOnOthersOpensNoTaskOnTheBundledRule(t *testing.T) {
	requested := slackItem(askThread, "s1", owedBy(ana))
	if cs := reconciled(t, onUnit(askThread, followed), []items.Item{requested}, me, nil, bundled, now); len(cs) != 0 {
		t.Fatalf("a Slack item waiting on someone else made %+v", cs)
	}
	if e := only(t, reconcile(t, facts(), []items.Item{item("a", owedBy(ana))}, nil, now)); e.Category != task.CategoryReady {
		t.Fatalf("a pull request's item I requested: %+v", e)
	}
}
