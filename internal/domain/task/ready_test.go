package task_test

import (
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
)

// accepted makes the item my own commitment, as the Slack extractor records an ask I took on.
func accepted(it *items.Item) {
	it.Kind, it.Basis, it.Assignees = items.Todo, items.SelfAssigned, []items.Person{meP}
}

func TestAConversationWhoseAsksITookOnOpensReady(t *testing.T) {
	its := []items.Item{slackItem(askThread, "s1", accepted), slackItem(askThread, "s2", accepted)}
	e := only(t, reconcile(t, onUnit(askThread), its, nil, now))
	if e.Category != task.CategoryReady || len(e.Items) != 2 {
		t.Fatalf("two commitments of mine: %+v", e)
	}
}

func TestAConversationWithAnAskINeverTookOnOpensInTheInbox(t *testing.T) {
	decided := func(it *items.Item) { accepted(it); it.Kind = items.Decision }
	for name, its := range map[string][]items.Item{
		"one ask beside a commitment": {slackItem(askThread, "s1", accepted), slackItem(askThread, "s2")},
		"an ask before a commitment":  {slackItem(askThread, "s1"), slackItem(askThread, "s2", accepted)},
		"a decision I took on":        {slackItem(askThread, "s1", decided)},
		"an ask assigned to me by someone else": {slackItem(askThread, "s1", func(it *items.Item) {
			it.Kind, it.Basis, it.Assignees = items.Todo, items.ExplicitMention, []items.Person{meP}
		})},
	} {
		if e := only(t, reconcile(t, onUnit(askThread), its, nil, now)); e.Category != task.CategoryInbox {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

func TestAnInboxConversationMovesToReadyOnceITakeOnEveryAsk(t *testing.T) {
	es := reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1"), slackItem(askThread, "s2")}, nil, now)
	es[0].Changed = false
	half := []items.Item{slackItem(askThread, "s1", accepted), slackItem(askThread, "s2")}
	if cs := reconciled(t, onUnit(askThread), half, me, es, bundled, now.Add(time.Hour)); len(cs) != 0 {
		t.Fatalf("one ask still waits for my decision: %+v", cs)
	}
	both := []items.Item{slackItem(askThread, "s1", accepted), slackItem(askThread, "s2", accepted)}
	cs := reconciled(t, onUnit(askThread), both, me, es, bundled, now.Add(time.Hour))
	if len(cs) != 1 || cs[0].Why != "you took on what it asks" {
		t.Fatalf("changes %+v", cs)
	}
	if e := cs[0].Task; e.Category != task.CategoryReady || e.State != "next" || !e.Changed || len(e.Items) != 2 {
		t.Fatalf("task %+v", e)
	}
	if again := reconciled(t, onUnit(askThread), both, me, apply(es, cs), bundled, now.Add(2*time.Hour)); len(again) != 0 {
		t.Fatalf("a second sync changed %+v", again)
	}
}

func TestATaskIMovedKeepsItsStateWhenITakeOnItsAsks(t *testing.T) {
	es := reconcile(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1")}, nil, now)
	for state, c := range map[task.State]task.Category{"waiting": task.CategoryReady, "someday": task.CategoryDeferred} {
		moved := only(t, es)
		moved.State, moved.Category, moved.Changed = state, c, false
		cs := reconciled(t, onUnit(askThread), []items.Item{slackItem(askThread, "s1", accepted)}, me, []task.Task{moved}, bundled, now.Add(time.Hour))
		if len(cs) != 0 {
			t.Errorf("%s: %+v", state, cs)
		}
	}
}

func TestAPullRequestStepOfMineKeepsItsTaskInTheInbox(t *testing.T) {
	mine := func(it *items.Item) { it.Basis, it.Assignees = items.SelfAssigned, []items.Person{meP} }
	e := only(t, reconcile(t, facts(followed), []items.Item{item("gh:attention", keyed, mine)}, nil, now))
	if e.Category != task.CategoryInbox {
		t.Fatalf("a pull request's ask I took on: %+v", e)
	}
	inbox := only(t, reconcile(t, facts(followed), []items.Item{item("gh:attention", keyed)}, nil, now))
	cs := reconciled(t, facts(followed), []items.Item{item("gh:address", keyed, mine)}, me, []task.Task{inbox}, bundled, now.Add(time.Hour))
	if len(cs) != 1 || cs[0].Task.Category != task.CategoryInbox || !slices.Contains(cs[0].Task.Items, ref(pr, "gh:address")) {
		t.Fatalf("a pull request's next step of mine: %+v", cs)
	}
}

// readyBy is the bundled profile with its ready rule replaced by one that records the facts each call reads.
type readyBy struct {
	bundledStates
	read *[]task.ItemFacts
}

func (p readyBy) Ready(f task.ItemFacts) (bool, error) {
	*p.read = append(*p.read, f)
	return false, nil
}

func TestTheProfileReadsWhetherAnItemWaitingOnMeIsReadyOverItsFacts(t *testing.T) {
	var read []task.ItemFacts
	mine := slackItem(askThread, "s1", accepted, func(it *items.Item) { it.WaitingOn = []items.Person{meP, bob} })
	reconciled(t, onUnit(askThread, followed), []items.Item{mine, slackItem(askThread, "s2", owedBy(ana))}, me, nil, readyBy{read: &read}, now)
	want := task.ItemFacts{UnitProvider: "slack", UnitFollowed: true, Kind: items.Todo, Waits: true, SelfAssigned: true, AssignedToMe: true}
	if len(read) != 1 || read[0] != want {
		t.Fatalf("the profile read %+v, want only %+v", read, want)
	}
}
