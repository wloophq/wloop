package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/api"
	"github.com/wloophq/wloop/internal/core/port"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/core/tasks/taskstest"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

func TestTaskViewServesPropsAndParent(t *testing.T) {
	t.Parallel()
	r := newTasksRig(t, nil)
	due := tasksNow.Add(48 * time.Hour)
	child := task.Task{ID: "t-c", State: "next", Category: task.CategoryReady, Title: "c", Parent: "t-p", Position: 1}
	child.SetProp("area", task.Value{Text: "OSS"}, task.WriterPerson, tasksNow)
	child.SetProp("due", task.Value{Time: due}, task.WriterPlugin, tasksNow)
	child.SetProp("contexts", task.Value{List: []string{"@reply"}}, task.WriterPerson, tasksNow)
	child.SetProp("size", task.Value{Dur: 30 * time.Minute}, task.WriterPerson, tasksNow)
	second := task.Task{ID: "t-d", State: "waiting", Category: task.CategoryWaiting, Title: "d", Parent: "t-p", Position: 2}
	r.put(t, task.Task{ID: "t-p", Props: task.Props{task.PropKind: {Text: task.KindProject}}, State: "next", Category: task.CategoryReady, Title: "P"}, second, child)
	var got api.TaskView
	if code := get(t, r.s, api.TaskPath("t-c"), &got); code != 200 {
		t.Fatalf("GET the task: %d", code)
	}
	if got.Category != "ready" || got.Parent != "t-p" {
		t.Errorf("category %q parent %q", got.Category, got.Parent)
	}
	want := map[string]string{"area": `"OSS"`, "due": `"` + due.Format(time.RFC3339) + `"`, "contexts": `["@reply"]`, "size": `"30m0s"`}
	for name, w := range want {
		if raw := string(got.Props[name]); raw != w {
			t.Errorf("prop %s %s, want %s", name, raw, w)
		}
	}
	if !got.PropTime("due").Equal(due) || !slices.Equal(got.PropList("contexts"), []string{"@reply"}) {
		t.Errorf("props %v", got.Props)
	}
	p := r.page(t, "view=next")
	i := slices.IndexFunc(p.Tasks, func(v api.TaskView) bool { return v.ID == "t-p" })
	if i < 0 || !slices.Equal(p.Tasks[i].Children, []string{"t-c", "t-d"}) {
		t.Fatalf("the project's children in %+v", p.Tasks)
	}
	var raw map[string]json.RawMessage
	b, _ := json.Marshal(got)
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"focus", "focus_auto", "contexts", "area", "project", "project_title", "deadline"} {
		if _, ok := raw[gone]; ok {
			t.Errorf("the wire still serves %s", gone)
		}
	}
}

// profileStates are a profile's states and opens rule a test changes, as a reload would; the bundled rule while
// opens is nil.
type profileStates struct {
	mu    sync.Mutex
	m     map[string]task.Category
	opens func(task.ItemFacts) bool
}

func (p *profileStates) setOpens(rule func(task.ItemFacts) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opens = rule
}

func (p *profileStates) Opens(f task.ItemFacts) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.opens == nil {
		return taskstest.BundledStates.Opens(f)
	}
	return p.opens(f), nil
}

func (p *profileStates) Ready(f task.ItemFacts) (bool, error) {
	return taskstest.BundledStates.Ready(f)
}

func (p *profileStates) UnitTask(provider unit.ProviderID) bool {
	return taskstest.BundledStates.UnitTask(provider)
}

func (p *profileStates) ReopensDropped(provider unit.ProviderID) bool {
	return taskstest.BundledStates.ReopensDropped(provider)
}

func (p *profileStates) AsksTitle(first string, more int) (string, error) {
	return taskstest.BundledStates.AsksTitle(first, more)
}

func (p *profileStates) set(m map[string]task.Category) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m = m
}

func (p *profileStates) CategoryOf(s string) (task.Category, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.m[s]
	return c, ok
}

func (p *profileStates) FirstOf(c task.Category) string { return taskstest.BundledStates.FirstOf(c) }

func (p *profileStates) Move(verb string) ([]string, string, bool) {
	return taskstest.BundledStates.Move(verb)
}

func (p *profileStates) Handler(verb string) string { return taskstest.BundledStates.Handler(verb) }

func (p *profileStates) PropOf(r task.Role) (string, []string) {
	return taskstest.BundledStates.PropOf(r)
}

func (p *profileStates) Gate(verb string) (gate.Gate, bool) {
	return taskstest.BundledStates.Gate(verb)
}

func TestTheSyncWorkerRecategorizesAtStartAndOnAReload(t *testing.T) {
	t.Parallel()
	states := &profileStates{m: map[string]task.Category{"next": task.CategoryReady, "blocked": task.CategoryReady}}
	r := newTasksRig(t, nil)
	r.g = coretasks.New(coretasks.Deps{States: states, Store: r.db.Tasks(), Items: r.ledger, Facts: coretasks.CardFacts{Cards: r.db.Cards()},
		Clock: fixedClock(tasksNow)})
	r.s.deps.Tasks = r.g
	r.put(t, task.Task{ID: "t-b", State: "blocked", Category: task.CategoryWaiting, Title: "b"})
	category := func() task.Category {
		e, err := r.db.Tasks().Task(context.Background(), "t-b")
		if err != nil {
			t.Fatal(err)
		}
		return e.Category
	}
	r.startSync(t)
	waitFor(t, func() bool { return category() == task.CategoryReady })
	states.set(map[string]task.Category{"next": task.CategoryReady})
	r.log.Note(port.TopicConfig)
	waitFor(t, func() bool {
		var h api.Health
		get(t, r.s, "/api/health", &h)
		return slices.ContainsFunc(h.Warnings, func(w string) bool { return strings.Contains(w, "states.blocked") })
	})
	if c := category(); c != task.CategoryReady {
		t.Errorf("a task in a removed state changed category to %s", c)
	}
}

func TestAProfileReloadSyncsEveryUnit(t *testing.T) {
	t.Parallel()
	states := &profileStates{m: map[string]task.Category{"inbox": task.CategoryInbox, "next": task.CategoryReady, "done": task.CategoryDone},
		opens: func(task.ItemFacts) bool { return false }}
	r := newTasksRig(t, nil)
	r.g = coretasks.New(coretasks.Deps{States: states, Store: r.db.Tasks(), Items: r.ledger, Facts: coretasks.CardFacts{Cards: r.db.Cards()},
		Me: meID, Clock: fixedClock(tasksNow)})
	r.s.deps.Tasks = r.g
	ana := items.Person{Key: "github:ana", Name: "ana"}
	requested := items.Op{Op: items.OpCreate, Unit: r7u, Item: "i2", Anchor: unit.Anchor{Ref: "user:i2"}, Fields: &items.Fields{Kind: ptrOf(items.Todo),
		Summary: ptrOf("ana sends the numbers"), Requester: &items.Person{Key: "github:me", Name: "me"}, WaitingOn: &[]items.Person{ana}}}
	if _, err := r.ledger.Apply(context.Background(), items.User, []items.Op{owedToMe(r7u, "i1"), requested}); err != nil {
		t.Fatal(err)
	}
	tasks := func() []task.Task {
		es, err := r.db.Tasks().TasksOf(context.Background(), r7u)
		if err != nil {
			t.Fatal(err)
		}
		return es
	}
	r.startSync(t)
	waitFor(t, func() bool { return len(tasks()) == 1 })
	states.setOpens(func(task.ItemFacts) bool { return true })
	r.log.Note(port.TopicConfig)
	waitFor(t, func() bool { return len(tasks()) == 2 })
}
