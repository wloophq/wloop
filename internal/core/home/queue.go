package home

import (
	"context"
	"slices"
	"time"

	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/decision"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// The kinds of a queue item's primary action.
const (
	ActionGate   = "gate"   // resolve the item's gate with the intent ID
	ActionAction = "action" // run the catalog action ID on the item's unit
	ActionOpen   = "open"   // open the item's unit at its source
	ActionRetry  = "retry"  // retry the delivery of the draft of the item's gate, which a person approved already
)

// Queue is a decision kind's items, the oldest decision first, and View, the view its items are drawn as rows of.
type Queue struct {
	Kind         decision.Kind
	View         task.View
	Title, Empty string
	Items        []Item
}

// Item is one decision: a task's open gate (Found.Gate), or a state of one of its units (Found.Unit, with
// Situation how the unit's situation reads). Word is what one such decision is, as the counters word it, and
// Tone its kind's.
type Item struct {
	Task      task.Task
	Found     decision.Found
	Situation string
	Primary   Action
	Word      string
	Tone      string
}

// Action is an item's primary action.
type Action struct {
	Kind, ID string
}

// Queue is kind k's items over the tasks of its view that keep takes (every one when nil), in the view's order,
// each item's own decision standing for its task's oldest when Lists is a DecisionOrder.
func (s Service) Queue(ctx context.Context, k decision.Kind, keep coretasks.Keep) (Queue, error) {
	kw := s.Words.Kind(k)
	sets, err := s.Lists.Sets(ctx, []task.View{kw.View}, keep)
	if err != nil {
		return Queue{}, err
	}
	q := Queue{Kind: k, View: kw.View, Title: kw.Queue, Empty: kw.Empty}
	if q.Items, err = s.items(ctx, k, sets[kw.View]); err != nil {
		return Queue{}, err
	}
	if q.Items, err = s.ordered(ctx, kw.View, q.Items); err != nil {
		return Queue{}, err
	}
	if p, ok := onePlugin(q.Items); ok {
		pk := s.Words.Plugin(p).Kinds[k]
		if pk.Queue != "" {
			q.Title = pk.Queue
		}
	}
	return q, nil
}

// QueueAll is the items of every kind that keep takes (every one when nil): the kinds in order, a kind order
// leaves out after the listed ones, each kind's items as its Queue lists them.
func (s Service) QueueAll(ctx context.Context, order []decision.Kind, sort decision.Sort, keep coretasks.Keep) ([]Item, error) {
	var out []Item
	for _, k := range decision.Ordered(order) {
		q, err := s.Queue(ctx, k, keep)
		if err != nil {
			return nil, err
		}
		out = append(out, q.Items...)
	}
	if sort == decision.SortNewest {
		slices.SortStableFunc(out, func(a, b Item) int { return b.Found.Since.Compare(a.Found.Since) })
	}
	return out, nil
}

// items are the items of the decisions of kind k ts wait on that Serves keeps, in ts's order, a task's oldest
// decision first: what a queue lists and its home counter counts.
func (s Service) items(ctx context.Context, k decision.Kind, ts []task.Task) ([]Item, error) {
	kw := s.Words.Kind(k)
	var out []Item
	for _, e := range ts {
		found, err := s.Decisions.Of(ctx, e)
		if err != nil {
			return nil, err
		}
		found = slices.Clone(found)
		slices.SortStableFunc(found, func(a, b decision.Found) int { return a.Since.Compare(b.Since) })
		for _, f := range found {
			if f.Kind == k {
				out = append(out, s.item(kw, e, f))
			}
		}
	}
	if s.Serves == nil || len(out) == 0 {
		return out, nil
	}
	return s.Serves.Servable(ctx, out)
}

// ordered are items as Lists, when a DecisionOrder, orders them in view; as they are otherwise.
func (s Service) ordered(ctx context.Context, view task.View, items []Item) ([]Item, error) {
	o, ok := s.Lists.(DecisionOrder)
	if !ok || len(items) < 2 {
		return items, nil
	}
	ts := make([]task.Task, len(items))
	since := make([]time.Time, len(items))
	for i, it := range items {
		ts[i], since[i] = it.Task, it.Found.Since
	}
	order, err := o.SortDecisions(ctx, view, ts, since)
	if err != nil {
		return nil, err
	}
	out := make([]Item, len(order))
	for i, j := range order {
		out[i] = items[j]
	}
	return out, nil
}

func (s Service) item(kw KindWords, e task.Task, f decision.Found) Item {
	it := Item{Task: e, Found: f, Word: s.noun(f.Unit.Provider, kw.Noun).For(s.Words.Form(1)), Tone: kw.Tone}
	if f.Gate != nil && f.Gate.Status != gate.Open {
		it.Primary = Action{Kind: ActionRetry}
		return it
	}
	if f.Gate != nil {
		it.Primary = Action{Kind: ActionGate, ID: primaryIntent(kw.Primary, f.Gate.Intents)}
		return it
	}
	pw := s.Words.Plugin(f.Unit.Provider)
	it.Situation = pw.Situations[f.Situation]
	if it.Situation == "" {
		it.Situation = f.Situation
	}
	switch p := pw.Primary[f.Kind]; p {
	case "", decision.Open:
		it.Primary = Action{Kind: ActionOpen}
	default:
		it.Primary = Action{Kind: ActionAction, ID: p}
	}
	return it
}

// primaryIntent is want when the gate offers it, else the gate's first intent.
func primaryIntent(want string, intents []string) string {
	if want != "" && slices.Contains(intents, want) {
		return want
	}
	if len(intents) == 0 {
		return ""
	}
	return intents[0]
}

// onePlugin is the plugin every item's unit is of; false when the items are of none or of several.
func onePlugin(items []Item) (unit.ProviderID, bool) {
	var p unit.ProviderID
	for i, it := range items {
		q := it.Found.Unit.Provider
		if q == "" || (i > 0 && q != p) {
			return "", false
		}
		p = q
	}
	return p, p != ""
}
