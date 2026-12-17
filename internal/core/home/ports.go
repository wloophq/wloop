// Package home composes the cockpit's home and decision queues from the profile's views, the decisions each
// task waits on and the words of the profile and its plugins.
package home

import (
	"context"
	"time"

	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/decision"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// Lists are the tasks of several views in one pass (coretasks.Service).
type Lists interface {
	Sets(ctx context.Context, views []task.View, keep coretasks.Keep) (map[task.View][]task.Task, error)
}

// DecisionOrder is Lists that also orders a queue's decisions as their kind's view sorts tasks, decision i of task
// ts[i] reading since[i], when it waits, as the task's decision since; the order is of indexes.
type DecisionOrder interface {
	SortDecisions(ctx context.Context, view task.View, ts []task.Task, since []time.Time) ([]int, error)
}

var _ DecisionOrder = (*coretasks.Service)(nil)

// Decisions are the decisions a task waits on, as the profile maps its open gates and its units' states.
type Decisions interface {
	Of(ctx context.Context, e task.Task) ([]decision.Found, error)
}

// Serves keeps the queue items that can be served, so every count of a queue counts what it serves.
type Serves interface {
	Servable(ctx context.Context, items []Item) ([]Item, error)
}

// Words are the profile's and the plugins' words in the served locale.
type Words interface {
	Profile() Profile
	Kind(k decision.Kind) KindWords
	Plugin(p unit.ProviderID) PluginWords
	// Form is the CLDR plural category of n in the served locale.
	Form(n int) string
}

// Forms are a text's plural forms by CLDR category; "other" is required.
type Forms map[string]string

// Or is f, else the first of others that holds a text.
func (f Forms) Or(others ...Forms) Forms {
	for _, x := range append([]Forms{f}, others...) {
		if len(x) > 0 {
			return x
		}
	}
	return nil
}

// For is the text of category form, else the "other" text.
func (f Forms) For(form string) string {
	if s, ok := f[form]; ok {
		return s
	}
	return f["other"]
}

// Profile is home.toml: the briefing's words and counters, the sections and the capture hint; Order is the
// order of the decision kinds a queue section lists and Sort how it lists them.
type Profile struct {
	Template, Join, LastJoin, End, Count, Empty string
	PerSentence                                 int
	Counters                                    []Counter
	Sections                                    []Section
	CaptureHint                                 string
	Order                                       []decision.Kind
	Sort                                        decision.Sort
}

// Counter counts a decision kind's decisions (Kind), one per item of its queue, or a view's tasks (View, with its
// own Noun and Clause); with Queue, its view draws the queue of every decision kind, whose items it counts.
type Counter struct {
	ID           string
	Kind         decision.Kind
	View         task.View
	Noun, Clause Forms
	Queue        bool
}

// Section is the first Limit rows of View, titled Label, each showing Time; with Queue, the first Limit items of
// the queue of every decision kind, which View draws.
type Section struct {
	ID          string
	View        task.View
	Label, Time string
	Limit       int
	Queue       bool
}

// KindWords are a decision kind's view and words; Primary is the gate intent a queue offers first, Tone the
// design token its items are drawn in.
type KindWords struct {
	View                  task.View
	Noun, Clause          Forms
	Queue, Empty, Primary string
	Tone                  string
}

// PluginWords are a plugin's noun, its words of each decision kind and what its queue offers first on each.
type PluginWords struct {
	Noun    Forms
	Kinds   map[decision.Kind]PluginKind
	Primary map[decision.Kind]string
	// Situations are how the plugin's situations read, by situation.
	Situations map[string]string
}

// PluginKind are a plugin's words of a decision kind, each empty when the kind's own stand.
type PluginKind struct {
	Clause       Forms
	Queue, Empty string
}
