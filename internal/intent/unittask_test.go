package intent

import (
	"strings"
	"testing"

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
	if got, err := d.AsksTitle("answer s1", 2); err != nil || got != "2 more after: answer s1" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := d.AsksTitle("answer s1", 0); err != nil || got != "0 more after: answer s1" {
		t.Fatalf("one ask: %q %v", got, err)
	}
}

func TestADerivedTitleThatCannotRenderIsAProblem(t *testing.T) {
	t.Parallel()
	_, problems := loadTasksWith(t, defaultTasks(t), "[derived]\ntitle = '{{.asks}}'\n")
	if !strings.Contains(problems, "derived.title") {
		t.Fatalf("problems %q", problems)
	}
}
