package intent

import (
	"strings"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	dunit "github.com/wloophq/wloop/internal/domain/unit"
)

func asksOfMe(u dunit.Unit, ids ...string) []items.Item {
	out := make([]items.Item, len(ids))
	for i, id := range ids {
		out[i] = requested(u, id, "slack:U000ANA", "slack:U000ME")
		out[i].Summary = "answer " + id
	}
	return out
}

func TestTheBundledProfileMakesASlackConversationOneTask(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	if !d.UnitTask("slack") || d.UnitTask(dunit.GitHub) {
		t.Fatalf("unit_task.providers %v", d.UnitTaskProviders)
	}
	cs, err := task.Reconcile(followed(opensDM), asksOfMe(opensDM, "s1", "s2"), opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || len(cs[0].Task.Items) != 2 {
		t.Fatalf("two asks of me in one DM segment: %+v %v", cs, err)
	}
	if got := cs[0].Task.Title; got != "answer s1 (+1 more)" {
		t.Errorf("title %q", got)
	}
}

func TestAUserProfileThatGroupsNoProviderKeepsATaskPerAsk(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "[unit_task]\nproviders = []\n")
	cs, err := task.Reconcile(followed(opensDM), asksOfMe(opensDM, "s1", "s2"), opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 2 {
		t.Fatalf("%+v %v", cs, err)
	}
}

func TestAUserProfileWordsTheTitleOfATaskWithSeveralAsks(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "[derived]\ntitle = '{{.more | printf \"%d\"}} more after: {{.first}}'\n")
	if got, err := d.RenderAsksTitle("answer s1", 2); err != nil || got != "2 more after: answer s1" {
		t.Fatalf("%q %v", got, err)
	}
	if got := d.AsksTitle("answer s1", 0); got != "0 more after: answer s1" {
		t.Fatalf("one ask: %q", got)
	}
}

func TestATitleThatFailsOnAShortSummaryFallsBackToTheSummary(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "[derived]\ntitle = '{{slice .first 0 15}}'\n")
	if _, err := d.RenderAsksTitle("fix it", 1); err == nil {
		t.Fatal("a slice past the summary rendered")
	}
	if got := d.AsksTitle("fix it", 1); got != "fix it" {
		t.Fatalf("title %q", got)
	}
	its := asksOfMe(opensDM, "s1", "s2")
	for i := range its {
		its[i].Summary = "fix it"
	}
	cs, err := task.Reconcile(followed(opensDM), its, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 || cs[0].Task.Title != "fix it" {
		t.Fatalf("%+v %v", cs, err)
	}
}

func TestADerivedTitleThatCannotRenderIsAProblem(t *testing.T) {
	t.Parallel()
	_, problems := loadTasksWith(t, defaultTasks(t), "[derived]\ntitle = '{{.asks}}'\n")
	if !strings.Contains(problems, "derived.title") {
		t.Fatalf("problems %q", problems)
	}
}

func TestTheBundledProfileBringsBackADroppedSlackConversationOnANewAsk(t *testing.T) {
	t.Parallel()
	d := bundledOpens(t, "")
	asks := asksOfMe(opensDM, "s1")
	cs, err := task.Reconcile(followed(opensDM), asks, opensMe, nil, d, opensNow)
	if err != nil || len(cs) != 1 {
		t.Fatalf("%+v %v", cs, err)
	}
	dropped := cs[0].Task
	dropped.State, dropped.Category, dropped.OpenChanged = "trash", task.CategoryDropped, opensNow.Add(time.Minute)
	if cs, err := task.Reconcile(followed(opensDM), asks, opensMe, []task.Task{dropped}, d, opensNow.Add(time.Hour)); err != nil || len(cs) != 0 {
		t.Fatalf("the ask I dismissed, extracted again: %+v %v", cs, err)
	}
	cs, err = task.Reconcile(followed(opensDM), asksOfMe(opensDM, "s1", "s2"), opensMe, []task.Task{dropped}, d, opensNow.Add(time.Hour))
	if err != nil || len(cs) != 1 || cs[0].Task.Category != task.CategoryInbox || !cs[0].Task.Changed {
		t.Fatalf("a new ask in the conversation I dismissed: %+v %v", cs, err)
	}
	kept := bundledOpens(t, "[unit_task]\nreopen_dropped = []\n")
	cs, err = task.Reconcile(followed(opensDM), asksOfMe(opensDM, "s1", "s2"), opensMe, []task.Task{dropped}, kept, opensNow.Add(time.Hour))
	if err != nil || len(cs) != 1 || cs[0].Task.Category != task.CategoryDropped {
		t.Fatalf("a profile that keeps it dropped: %+v %v", cs, err)
	}
}
