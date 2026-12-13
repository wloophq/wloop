package intent

import (
	"strings"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	dunit "github.com/wloophq/wloop/internal/domain/unit"
)

var (
	opensNow  = time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	opensMe   = task.Me{Keys: []string{"github:me", "slack:U000ME"}}
	opensDM   = dunit.Unit{Provider: "slack", Key: "T1/D9/2.2"}
	opensPR   = dunit.Unit{Provider: dunit.GitHub, Key: "acme/api#7"}
	followed  = func(u dunit.Unit) task.UnitFacts { return task.UnitFacts{Unit: u, Cares: true, Carded: true} }
	requested = func(u dunit.Unit, id, me, other string) items.Item {
		return items.Item{ID: id, Unit: u, Kind: "request", Summary: "send the numbers", State: "open", Requester: items.Person{Key: me},
			WaitingOn: []items.Person{{Key: other}}, CreatedAt: opensNow.Add(-time.Hour)}
	}
)

func bundledOpens(t *testing.T, user string) TasksDef {
	t.Helper()
	d, problems := loadTasksWith(t, defaultTasks(t), user)
	if problems != "" {
		t.Fatal(problems)
	}
	return d
}

func TestASlackItemWaitingOnSomeoneElseOpensNoTask(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	it := requested(opensDM, "s1", "slack:U000ME", "slack:U000ANA")
	cs, err := task.Reconcile(followed(opensDM), []items.Item{it}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 0 {
		t.Fatalf("an item I requested in a DM, waiting on someone else: %+v %v", cs, err)
	}
	asked := it
	asked.WaitingOn = []items.Person{{Key: "slack:U000ME"}}
	cs, err = task.Reconcile(followed(opensDM), []items.Item{asked}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || cs[0].Task.Category != task.CategoryInbox {
		t.Fatalf("an item waiting on me: %+v %v", cs, err)
	}
}

func TestTheReadyTaskOfASlackItemWaitingOnSomeoneElseResolves(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	it := requested(opensDM, "s1", "slack:U000ME", "slack:U000ANA")
	ref := task.ItemRef{Unit: opensDM, Item: "s1"}
	ready := task.Task{ID: task.DerivedID(opensDM, "s1"), State: "next", Category: task.CategoryReady, Title: it.Summary, Units: []dunit.Unit{opensDM},
		Items: []task.ItemRef{ref}, Origin: task.OriginDerived, Created: opensNow.Add(-time.Hour), Updated: opensNow.Add(-time.Hour)}
	cs, err := task.Reconcile(followed(opensDM), []items.Item{it}, opensMe, []task.Task{ready}, d, opensNow)
	if err != nil || len(cs) != 1 {
		t.Fatalf("%+v %v", cs, err)
	}
	if c := cs[0]; c.Op != task.OpResolve || c.Why != "no item calls for it" || c.Task.Category != task.CategoryDone || len(c.Task.Items) != 0 {
		t.Fatalf("change %+v", c)
	}
}

func TestAPullRequestItemIRequestedStillOpensAReadyTask(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	it := requested(opensPR, "gh1", "github:me", "github:ana")
	cs, err := task.Reconcile(task.UnitFacts{Unit: opensPR}, []items.Item{it}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || cs[0].Op != task.OpCreate || cs[0].Task.Category != task.CategoryReady {
		t.Fatalf("%+v %v", cs, err)
	}
	others := it
	others.Requester = items.Person{Key: "github:bob"}
	cs, err = task.Reconcile(task.UnitFacts{Unit: opensPR}, []items.Item{others}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 0 {
		t.Fatalf("an ask between others on a pull request I do not follow: %+v %v", cs, err)
	}
	held := task.Task{ID: task.DerivedID(opensPR, "gh1"), State: "next", Category: task.CategoryReady, Title: it.Summary, Units: []dunit.Unit{opensPR},
		Items: []task.ItemRef{{Unit: opensPR, Item: "gh1"}}, Origin: task.OriginDerived, Created: opensNow.Add(-time.Hour), Updated: opensNow.Add(-time.Hour)}
	cs, err = task.Reconcile(task.UnitFacts{Unit: opensPR}, []items.Item{others}, opensMe, []task.Task{held}, d, opensNow)
	if err != nil || len(cs) != 0 {
		t.Fatalf("an open task keeps an item it holds while it waits on someone: %+v %v", cs, err)
	}
}

func TestAUserProfileOverridesWhichItemsOpenATask(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "[opens]\nexpr = 'item.unit_provider == \"slack\" && item.requested_by_me'\n")
	it := requested(opensDM, "s1", "slack:U000ME", "slack:U000ANA")
	cs, err := task.Reconcile(task.UnitFacts{Unit: opensDM}, []items.Item{it}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || cs[0].Task.Category != task.CategoryReady {
		t.Fatalf("%+v %v", cs, err)
	}
	pr := requested(opensPR, "gh1", "github:me", "github:ana")
	if cs, err := task.Reconcile(task.UnitFacts{Unit: opensPR}, []items.Item{pr}, opensMe, nil, d, opensNow); err != nil || len(cs) != 0 {
		t.Fatalf("a pull request's item under the user's rule: %+v %v", cs, err)
	}
}

func TestAnOpensExprThatDoesNotCompileIsAProblem(t *testing.T) {
	t.Parallel()
	_, problems := loadTasksWith(t, defaultTasks(t), "[opens]\nexpr = 'item.wait'\n")
	if !strings.Contains(problems, "opens.expr") || !strings.Contains(problems, "item.waits") {
		t.Fatalf("problems %q", problems)
	}
}

func TestTheBundledProfileOpensReadyWhatIAcceptedInSlack(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	ask := requested(opensDM, "s1", "slack:U000ANA", "slack:U000ME")
	took := ask
	took.Kind, took.Basis, took.Assignees = items.Todo, items.SelfAssigned, []items.Person{{Key: "slack:U000ME"}}
	for name, c := range map[string]struct {
		it   items.Item
		u    dunit.Unit
		want task.Category
	}{
		"an ask of me":                  {it: ask, u: opensDM, want: task.CategoryInbox},
		"an ask I accepted":             {it: took, u: opensDM, want: task.CategoryReady},
		"a pull request's step of me":   {it: withUnit(took, opensPR), u: opensPR, want: task.CategoryInbox},
		"a decision I took on in Slack": {it: withKind(took, items.Decision), u: opensDM, want: task.CategoryInbox},
	} {
		cs, err := task.Reconcile(followed(c.u), []items.Item{c.it}, opensMe, nil, d, opensNow)
		if err != nil || len(cs) != 1 || cs[0].Task.Category != c.want {
			t.Errorf("%s: %+v %v, want %s", name, cs, err, c.want)
		}
	}
}

func TestAUserProfileDecidesWhichAsksOfMeAreReady(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "[opens]\nready = 'item.kind == \"question\"'\n")
	ask := requested(opensPR, "q1", "github:ana", "github:me")
	ask.Kind = items.Question
	cs, err := task.Reconcile(followed(opensPR), []items.Item{ask}, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || cs[0].Task.Category != task.CategoryReady {
		t.Fatalf("%+v %v", cs, err)
	}
	never := bundledOpens(t, "[opens]\nready = 'false'\n")
	if ok, err := never.Ready(task.ItemFacts{UnitProvider: "slack", Kind: items.Todo, SelfAssigned: true}); ok || err != nil {
		t.Fatalf("a profile that keeps every ask in the inbox: %v %v", ok, err)
	}
	if _, problems := loadTasksWith(t, defaultTasks(t), "[opens]\nready = 'item.nope'\n"); !strings.Contains(problems, "opens.ready") {
		t.Fatalf("problems %q", problems)
	}
}

func withUnit(it items.Item, u dunit.Unit) items.Item { it.Unit = u; return it }

func withKind(it items.Item, k items.Kind) items.Item { it.Kind = k; return it }
