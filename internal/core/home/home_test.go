package home_test

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/core/home"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/decision"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

var t0 = time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

type fakeLists struct {
	sets  map[task.View][]task.Task
	asked [][]task.View
}

func (f *fakeLists) Sets(ctx context.Context, views []task.View, keep coretasks.Keep) (map[task.View][]task.Task, error) {
	f.asked = append(f.asked, views)
	out := map[task.View][]task.Task{}
	for _, v := range views {
		for _, e := range f.sets[v] {
			if keep != nil {
				if k, err := keep(ctx, e); err != nil || !k {
					continue
				}
			}
			out[v] = append(out[v], e)
		}
	}
	return out, nil
}

type fakeDecisions map[task.ID][]decision.Found

func (f fakeDecisions) Of(_ context.Context, e task.Task) ([]decision.Found, error) {
	return f[e.ID], nil
}

type fakeWords struct {
	profile home.Profile
	kinds   map[decision.Kind]home.KindWords
	plugins map[unit.ProviderID]home.PluginWords
}

func (w fakeWords) Profile() home.Profile                       { return w.profile }
func (w fakeWords) Kind(k decision.Kind) home.KindWords         { return w.kinds[k] }
func (w fakeWords) Plugin(p unit.ProviderID) home.PluginWords   { return w.plugins[p] }
func (w fakeWords) Form(n int) string                           { return map[bool]string{true: "one", false: "other"}[n == 1] }
func plural(one, other string) home.Forms                       { return home.Forms{"one": one, "other": other} }
func found(k decision.Kind, p unit.ProviderID) []decision.Found { return foundAt(k, p, t0) }
func foundAt(k decision.Kind, p unit.ProviderID, at time.Time) []decision.Found {
	f := decision.Found{Kind: k, Since: at}
	if p != "" {
		f.Unit = unit.Unit{Provider: p, Key: "k"}
	}
	return []decision.Found{f}
}

func words() fakeWords {
	return fakeWords{
		profile: home.Profile{Template: "default", Join: ", ", LastJoin: " and ", End: ".", Count: "{n} {noun}", PerSentence: 3, Empty: "All clear.",
			Counters: []home.Counter{{ID: "answer", Kind: decision.Answer}, {ID: "last-step", Kind: decision.LastStep},
				{ID: "loop", View: "in-loop", Noun: plural("task", "tasks"), Clause: home.Forms{"other": "the loop handles {counter}"}}},
			Sections: []home.Section{{ID: "blocked", View: "home-blocked", Label: "Blocked by you", Time: "owed", Limit: 3}},
		},
		kinds: map[decision.Kind]home.KindWords{
			decision.Answer:   {View: "decide-answer", Noun: plural("question", "questions"), Clause: home.Forms{"other": "the agent has {counter} for you"}},
			decision.LastStep: {View: "decide-last-step", Noun: plural("item", "items"), Clause: plural("{counter} only waits for its last step", "{counter} only wait for their last step")},
		},
		plugins: map[unit.ProviderID]home.PluginWords{
			"alpha": {Noun: plural("alpha item", "alpha items"), Kinds: map[decision.Kind]home.PluginKind{decision.LastStep: {Clause: plural("{counter} only waits for alpha", "{counter} only wait for alpha")}}},
			"beta":  {Noun: plural("beta thread", "beta threads")},
		},
	}
}

func tasks(prefix string, n int) []task.Task {
	out := make([]task.Task, n)
	for i := range out {
		out[i] = task.Task{ID: task.ID(fmt.Sprintf("%s-%d", prefix, i)), Title: fmt.Sprintf("%s %d", prefix, i)}
	}
	return out
}

// sentence is the briefing's sentence i, its counters written as [label].
func sentence(h home.Home, i int) string {
	var b strings.Builder
	for _, p := range h.Sentences[i] {
		if p.Counter >= 0 {
			fmt.Fprintf(&b, "[%s]", h.Counts[p.Counter].Label)
		} else {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func service(lists *fakeLists, d fakeDecisions, w fakeWords) home.Service {
	return home.Service{Lists: lists, Decisions: d, Words: w}
}

func TestBriefingOmitsZeroCounters(t *testing.T) {
	answers := tasks("q", 2)
	d := fakeDecisions{"q-0": found(decision.Answer, ""), "q-1": found(decision.Answer, "")}
	h, err := service(&fakeLists{sets: map[task.View][]task.Task{"decide-answer": answers}}, d, words()).Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Sentences) != 1 || sentence(h, 0) != "The agent has [2 questions] for you." {
		t.Fatalf("sentences %+v", h.Sentences)
	}
	if len(h.Counts) != 3 || h.Counts[1].N != 0 || h.Counts[0].View != "decide-answer" {
		t.Fatalf("counts %+v, want every counter in profile order", h.Counts)
	}
}

func TestBriefingPluginAloneUsesItsCopy(t *testing.T) {
	ts := tasks("a", 3)
	d := fakeDecisions{}
	for _, e := range ts {
		d[e.ID] = found(decision.LastStep, "alpha")
	}
	h, _ := service(&fakeLists{sets: map[task.View][]task.Task{"decide-last-step": ts}}, d, words()).Home(context.Background())
	if got := sentence(h, 0); got != "[3 alpha items] only wait for alpha." {
		t.Fatalf("sentence %q", got)
	}
	if n := h.Counts[1].Nouns; len(n) != 1 || n[0].Plugin != "alpha" || n[0].N != 3 || n[0].Noun != "alpha items" {
		t.Fatalf("nouns %+v", n)
	}
}

func TestBriefingSeveralPluginsListEachNoun(t *testing.T) {
	ts := tasks("x", 5)
	d := fakeDecisions{}
	for i, e := range ts {
		d[e.ID] = found(decision.LastStep, map[bool]unit.ProviderID{true: "alpha", false: "beta"}[i < 3])
	}
	h, _ := service(&fakeLists{sets: map[task.View][]task.Task{"decide-last-step": ts}}, d, words()).Home(context.Background())
	if got := sentence(h, 0); got != "[3 alpha items and 2 beta threads] only wait for their last step." {
		t.Fatalf("sentence %q", got)
	}
}

func TestBriefingPluralCategory(t *testing.T) {
	ts := tasks("a", 1)
	d := fakeDecisions{"a-0": found(decision.LastStep, "")}
	h, _ := service(&fakeLists{sets: map[task.View][]task.Task{"decide-last-step": ts}}, d, words()).Home(context.Background())
	if got := sentence(h, 0); got != "[1 item] only waits for its last step." {
		t.Fatalf("sentence %q", got)
	}
}

func TestBriefingSplitsSentences(t *testing.T) {
	w := words()
	w.profile.Counters = nil
	sets := map[task.View][]task.Task{}
	for i := range 5 {
		v := task.View(fmt.Sprintf("v%d", i))
		w.profile.Counters = append(w.profile.Counters, home.Counter{ID: string(v), View: v, Noun: plural("task", "tasks"), Clause: home.Forms{"other": "clause " + string(v) + " {counter}"}})
		sets[v] = tasks(string(v), i+1)
	}
	h, _ := service(&fakeLists{sets: sets}, fakeDecisions{}, w).Home(context.Background())
	if len(h.Sentences) != 2 {
		t.Fatalf("%d sentences", len(h.Sentences))
	}
	if got := sentence(h, 0); got != "Clause v0 [1 task], clause v1 [2 tasks] and clause v2 [3 tasks]." {
		t.Fatalf("first %q", got)
	}
	if got := sentence(h, 1); got != "Clause v3 [4 tasks] and clause v4 [5 tasks]." {
		t.Fatalf("second %q", got)
	}
}

func TestBriefingEmpty(t *testing.T) {
	h, _ := service(&fakeLists{}, fakeDecisions{}, words()).Home(context.Background())
	if len(h.Sentences) != 0 || h.Empty != "All clear." {
		t.Fatalf("home %+v", h)
	}
}

func TestSectionsLimitAndTotal(t *testing.T) {
	blocked := tasks("b", 5)
	lists := &fakeLists{sets: map[task.View][]task.Task{"home-blocked": blocked}}
	h, _ := service(lists, fakeDecisions{}, words()).Home(context.Background())
	s := h.Sections[0]
	if len(s.Tasks) != 3 || s.Tasks[0].ID != "b-0" || s.Tasks[2].ID != "b-2" || s.Total != 5 || s.Label != "Blocked by you" {
		t.Fatalf("section %+v", s)
	}
	if len(lists.asked) != 1 {
		t.Fatalf("Sets called %d times, want one pass", len(lists.asked))
	}
}

func TestHomeNamesNoProvider(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if name := e.Name(); strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if _, ok := n.(*ast.ImportSpec); ok {
					return false
				}
				var text string
				switch x := n.(type) {
				case *ast.BasicLit:
					text = x.Value
				case *ast.Ident:
					text = x.Name
				case *ast.Comment:
					text = x.Text
				}
				for _, provider := range []string{"github", "slack"} {
					if strings.Contains(strings.ToLower(text), provider) {
						t.Errorf("%s names %s: %s", name, provider, text)
					}
				}
				return true
			})
		}
	}
}

func TestAQueueSectionListsTheQueueOfEveryKindInOrder(t *testing.T) {
	w := words()
	w.profile.Order = []decision.Kind{decision.LastStep, decision.Answer}
	w.profile.Sections = []home.Section{{ID: "needs-you", View: "needs-you", Label: "Needs you", Limit: 2, Queue: true}}
	asked, stuck := tasks("a", 2), tasks("l", 1)
	slices.Reverse(asked)
	lists := &fakeLists{sets: map[task.View][]task.Task{"decide-answer": asked, "decide-last-step": stuck, "needs-you": tasks("x", 9)}}
	d := fakeDecisions{"a-0": foundAt(decision.Answer, "", t0.Add(time.Hour)), "a-1": foundAt(decision.Answer, "", t0), "l-0": found(decision.LastStep, "alpha")}
	h, err := service(lists, d, w).Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := h.Sections[0]
	if len(s.Tasks) != 0 || s.Total != 3 || len(s.Items) != 2 || s.Items[0].Task.ID != "l-0" || s.Items[1].Task.ID != "a-1" {
		t.Fatalf("section %+v, want the first two items of the queue of every kind, last-step first, then the first question of its view", s)
	}
}

func TestAQueueCounterCountsTheQueuesItemsReadOnceWithItsSection(t *testing.T) {
	w := words()
	w.profile.Order = []decision.Kind{decision.Answer, decision.LastStep}
	w.profile.Counters = []home.Counter{{ID: "needs-you", View: "needs-you", Queue: true, Noun: plural("task", "tasks"), Clause: plural("{counter} needs you", "{counter} need you")}}
	w.profile.Sections = []home.Section{{ID: "needs-you", View: "needs-you", Label: "Needs you", Limit: 1, Queue: true}}
	twice := tasks("a", 1)
	lists := &fakeLists{sets: map[task.View][]task.Task{"decide-answer": twice, "needs-you": tasks("x", 9)}}
	d := fakeDecisions{"a-0": append(foundAt(decision.Answer, "", t0), foundAt(decision.Answer, "", t0.Add(time.Hour))...)}
	h, err := service(lists, d, w).Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c := h.Counts[0]; c.N != 2 || c.Label != "2 tasks" || h.Sections[0].Total != 2 {
		t.Fatalf("counter %+v, section total %d: want both to count the queue's two items", c, h.Sections[0].Total)
	}
	if n := len(lists.asked); n != len(decision.Ordered(w.profile.Order)) {
		t.Fatalf("Sets called %d times, want once per kind of one queue read and no read of the queue's own view", n)
	}
}

func TestTheQueueOfEveryKindSortedNewestListsItsItemsNewestFirstAcrossKinds(t *testing.T) {
	w := words()
	w.profile.Order = []decision.Kind{decision.LastStep, decision.Answer}
	w.profile.Sort = decision.SortNewest
	w.profile.Sections = []home.Section{{ID: "needs-you", View: "needs-you", Label: "Needs you", Limit: 3, Queue: true}}
	lists := &fakeLists{sets: map[task.View][]task.Task{"decide-answer": tasks("a", 2), "decide-last-step": tasks("l", 1), "needs-you": tasks("x", 9)}}
	d := fakeDecisions{"a-0": foundAt(decision.Answer, "", t0.Add(2*time.Hour)), "a-1": foundAt(decision.Answer, "", t0), "l-0": foundAt(decision.LastStep, "alpha", t0.Add(time.Hour))}
	h, err := service(lists, d, w).Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range h.Sections[0].Items {
		got = append(got, string(it.Task.ID))
	}
	if !slices.Equal(got, []string{"a-0", "l-0", "a-1"}) {
		t.Fatalf("items %v, want the newest decision first whatever its kind", got)
	}
}

// dropping serves every item but those of task id.
type dropping task.ID

func (d dropping) Servable(_ context.Context, items []home.Item) ([]home.Item, error) {
	return slices.DeleteFunc(slices.Clone(items), func(it home.Item) bool { return it.Task.ID == task.ID(d) }), nil
}

func TestEveryCountOfTheHomeCountsTheItemsItServes(t *testing.T) {
	w := words()
	w.profile.Counters = []home.Counter{{ID: "answer", Kind: decision.Answer}, {ID: "needs-you", View: "needs-you", Queue: true, Noun: plural("thing", "things")}}
	w.profile.Sections = []home.Section{{ID: "needs-you", View: "needs-you", Limit: 5, Queue: true}}
	d := fakeDecisions{"q-0": found(decision.Answer, "alpha"), "q-1": found(decision.Answer, "alpha")}
	s := service(&fakeLists{sets: map[task.View][]task.Task{"decide-answer": tasks("q", 2)}}, d, w)
	s.Serves = dropping("q-1")
	h, err := s.Home(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if kind, all, sec := h.Counts[0], h.Counts[1].N, h.Sections[0]; kind.N != 1 || len(kind.Nouns) != 1 || kind.Nouns[0].N != 1 || all != 1 || sec.Total != 1 || len(sec.Items) != 1 {
		t.Fatalf("answer counter %+v, queue counter %d, section %d of %d items; want each to count the 1 item served", kind, all, len(sec.Items), sec.Total)
	}
	q, err := s.Queue(context.Background(), decision.Answer, nil)
	if err != nil || len(q.Items) != 1 || q.Items[0].Task.ID != "q-0" {
		t.Fatalf("queue %+v, %v; want the served item alone", q.Items, err)
	}
}
