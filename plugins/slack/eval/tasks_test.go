package eval

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wloophq/wloop/plugins/slack/extract"
	"github.com/wloophq/wloop/plugins/slack/host"
)

const (
	taskViewer = "U0000000001"
	taskOther  = "U0000000002"
)

// tasksAsker answers each extraction by the fixture's first message: "ask"
// waits on the viewer, "twice" twice, "settled" is resolved, "mine" was
// requested by the viewer and waits on someone else, anything else is someone
// else's and waits on them.
type tasksAsker struct{ scripted }

func (a *tasksAsker) Ask(ctx context.Context, q host.Ask) (host.Answer, error) {
	ans, err := a.scripted.Ask(ctx, q)
	if err != nil || q.Schema != extractionSchema() {
		return ans, err
	}
	f := a.fixtureOf(q.Prompt)
	var out map[string]any
	if err := json.Unmarshal(ans.JSON, &out); err != nil {
		return ans, err
	}
	item := out["items"].([]any)[0].(map[string]any)
	waits := func(id string) []any { return []any{map[string]any{"id": id, "name": ""}} }
	switch text := f.Messages[0].Text; {
	case strings.HasPrefix(text, "twice"):
		second := map[string]any{}
		for k, v := range item {
			second[k] = v
		}
		second["ref"] = "n2"
		out["items"] = []any{item, second}
	case strings.HasPrefix(text, "settled"):
		item["state"] = "resolved"
		item["resolution"] = "done"
	case strings.HasPrefix(text, "ask"):
	case strings.HasPrefix(text, "mine"):
		item["requester"] = map[string]any{"id": taskViewer, "name": ""}
		item["assignees"], item["waiting_on"] = waits(taskOther), waits(taskOther)
	default:
		item["assignees"], item["waiting_on"] = waits(taskOther), waits(taskOther)
	}
	ans.JSON, _ = json.Marshal(out)
	return ans, nil
}

func taskFixture(id, text string, expect *Expect) Fixture {
	return Fixture{ID: id, Kind: "thread", ChannelID: "C0000000001", ChannelType: "channel", Now: DefaultNow, Expect: expect,
		Messages: []Message{{TS: "1792500" + id[1:] + ".000100", UserID: taskOther, UserName: "ann", Text: text}}}
}

func dmFixtureOf(f Fixture) Fixture {
	f.ChannelType = "im"
	return f
}

func tasksSet() Set {
	return Set{Viewer: extract.Viewer{ID: taskViewer, Name: "Vera"}, Users: map[string]string{taskViewer: "Vera", taskOther: "ann"}, Fixtures: []Fixture{
		taskFixture("x001", "ask: send the budget", &Expect{Task: true, Class: "real"}),
		taskFixture("x002", "ask: join the 3pm call", &Expect{Class: "meeting"}),
		taskFixture("x003", "fyi: the deploy went out", &Expect{Class: "others"}),
		taskFixture("x004", "fyi: the review is with you", &Expect{Task: true, Class: "real"}),
		taskFixture("x005", "twice: rotate both keys", &Expect{Task: true, Class: "real"}),
		taskFixture("x006", "settled: the budget was sent", &Expect{Class: "others"}),
		taskFixture("x007", "ask: no label here", nil),
		taskFixture("x008", "mine: send me the numbers", &Expect{Task: true, Class: "real"}),
		dmFixtureOf(taskFixture("x009", "fyi: lunch moved to noon", &Expect{Class: "meeting"})),
	}}
}

func TestTasksScoresWhetherAnOpenItemWaitsOnTheViewer(t *testing.T) {
	set := tasksSet()
	a := &tasksAsker{scripted{set: set}}
	o := options(t, a, set)
	rep, err := RunTasks(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	s := rep.Score
	if s.Fixtures != 8 || s.TP != 2 || s.FP != 1 || s.FN != 2 || s.TN != 3 {
		t.Fatalf("inbox confusion %+v", s)
	}
	if s.Precision != 2.0/3 || s.Recall != 0.5 {
		t.Errorf("inbox precision %v recall %v", s.Precision, s.Recall)
	}
	if s.ViewerItemsPerTask != 4.0/3 {
		t.Errorf("viewer items per predicted task %v, want 4/3", s.ViewerItemsPerTask)
	}
	if s.FalsePositives["meeting"] != 1 || s.FalseNegatives["real"] != 2 {
		t.Errorf("inbox by class: fp %v fn %v", s.FalsePositives, s.FalseNegatives)
	}
	tasks := rep.Tasks
	if tasks.TP != 3 || tasks.FP != 2 || tasks.FN != 1 || tasks.TN != 2 || tasks.ViewerItemsPerTask != 6.0/5 {
		t.Fatalf("any-task confusion %+v, want the viewer's request and the DM to open tasks too", tasks)
	}
	if n := len(a.byStage()["ledger"]); n != 8 || len(a.calls) != 8 {
		t.Errorf("%d extraction calls of %d, want only the 8 labeled fixtures extracted", n, len(a.calls))
	}
	var file TasksFile
	if err := readJSON(filepath.Join(o.Out, o.Label, "tasks.json"), &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Fixtures) != 8 || file.Score.TP != 2 || file.Tasks.TP != 3 {
		t.Fatalf("tasks.json %+v", file)
	}
	for _, f := range file.Fixtures {
		if f.ID == "x005" && (!f.Predicted || len(f.ViewerItems) != 2) {
			t.Errorf("x005 %+v", f)
		}
	}
}

func TestTasksRefusesASetWithoutExpectations(t *testing.T) {
	set := tasksSet()
	set.Fixtures = set.Fixtures[6:7]
	a := &tasksAsker{scripted{set: set}}
	if _, err := RunTasks(context.Background(), options(t, a, set)); err == nil {
		t.Fatal("a set with no expectation ran")
	}
	if len(a.calls) != 0 {
		t.Errorf("%d calls before refusing", len(a.calls))
	}
}
