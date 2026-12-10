package eval

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/wloophq/wloop/plugins/slack/extract"
	"github.com/wloophq/wloop/plugins/slack/host"
)

// TaskScore is how well a prediction of whether a conversation gets a task
// matches the fixtures' expectations.
type TaskScore struct {
	Fixtures  int     `json:"fixtures"`
	TP        int     `json:"tp"`
	FP        int     `json:"fp"`
	FN        int     `json:"fn"`
	TN        int     `json:"tn"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	// ViewerItemsPerTask is the mean count of the items behind the prediction over the fixtures predicted a task.
	ViewerItemsPerTask float64        `json:"viewer_items_per_task"`
	FalsePositives     map[string]int `json:"false_positives"`
	FalseNegatives     map[string]int `json:"false_negatives"`
	Failed             int            `json:"failed"`
	SpentUSD           float64        `json:"spent_usd"`
}

// TaskResult is one fixture's answer. Predicted: an open item waits on the
// viewer, which opens a task in the Inbox. Tasked: any open item opens a task,
// the Inbox one or a Ready one for an item the viewer requested, is assigned
// with no other assignee owing it, or that sits in a conversation the viewer
// cares about, as the loop decides which items call for a task.
type TaskResult struct {
	ID          string   `json:"id"`
	Expect      Expect   `json:"expect"`
	Predicted   bool     `json:"predicted"`
	ViewerItems []string `json:"viewer_items"`
	Tasked      bool     `json:"tasked"`
	ReadyItems  []string `json:"ready_items"`
}

// TasksFile is what RunTasks writes to <out>/<label>/tasks.json: Score
// scores Predicted, Tasks scores Tasked.
type TasksFile struct {
	Score    TaskScore    `json:"score"`
	Tasks    TaskScore    `json:"tasks"`
	Fixtures []TaskResult `json:"fixtures"`
}

type TasksReport struct {
	Score, Tasks TaskScore
}

// RunTasks extracts every selected fixture that carries an expectation,
// caching the ledger as Run does, and scores the answers against them.
func RunTasks(ctx context.Context, o Options) (TasksReport, error) {
	r, v, err := o.runner()
	if err != nil {
		return TasksReport{}, err
	}
	var runs []fixtureRun
	for _, f := range r.o.selected() {
		if f.Expect == nil {
			continue
		}
		fr, err := r.prepare(f, v)
		if err != nil {
			return TasksReport{}, err
		}
		if err := r.precheckLedger(fr); err != nil {
			return TasksReport{}, err
		}
		runs = append(runs, fr)
	}
	if len(runs) == 0 {
		return TasksReport{}, errors.New("no selected fixture carries an expectation")
	}
	var (
		mu      sync.Mutex
		results []TaskResult
	)
	_, failed, err := r.each(ctx, runs, func(ctx context.Context, fr fixtureRun) (string, error) {
		es := r.extractorStage(fr)
		res, _, err := extract.Extract(ctx, es, r.extractAsk(fr.in), fr.in)
		if errors.Is(err, host.ErrUnfit) {
			es.forget()
		}
		if err != nil {
			return "", fmt.Errorf("extraction: %w", err)
		}
		tr := TaskResult{ID: fr.f.ID, Expect: *fr.f.Expect, ViewerItems: viewerItems(res, v.ID), ReadyItems: readyItems(res, v.ID, cares(fr.f))}
		tr.Predicted = len(tr.ViewerItems) > 0
		tr.Tasked = tr.Predicted || len(tr.ReadyItems) > 0
		mu.Lock()
		results = append(results, tr)
		mu.Unlock()
		return fmt.Sprintf("expect=%t predicted=%t tasked=%t class=%s", tr.Expect.Task, tr.Predicted, tr.Tasked, tr.Expect.Class), nil
	})
	spent, stopped := r.budget.state()
	rep := TasksReport{
		Score: scoreTasks(results, func(t TaskResult) (bool, []string) { return t.Predicted, t.ViewerItems }),
		Tasks: scoreTasks(results, func(t TaskResult) (bool, []string) {
			return t.Tasked, append(slices.Clone(t.ViewerItems), t.ReadyItems...)
		}),
	}
	rep.Score.Failed, rep.Score.SpentUSD = failed, spent
	rep.Tasks.Failed, rep.Tasks.SpentUSD = failed, spent
	if err != nil {
		return rep, err
	}
	slices.SortFunc(results, func(a, b TaskResult) int { return strings.Compare(a.ID, b.ID) })
	if err := writeJSON(filepath.Join(r.o.Out, r.o.Label, "tasks.json"), TasksFile{Score: rep.Score, Tasks: rep.Tasks, Fixtures: results}); err != nil {
		return rep, err
	}
	fmt.Fprintf(r.o.Log, "%s: $%.2f spent, %d failed; inbox precision %.2f, recall %.2f; any task precision %.2f, recall %.2f\n",
		r.o.Label, spent, failed, rep.Score.Precision, rep.Score.Recall, rep.Tasks.Precision, rep.Tasks.Recall)
	switch {
	case stopped:
		return rep, fmt.Errorf("%w ($%.2f of $%.2f spent)", ErrBudget, spent, r.o.MaxUSD)
	case failed > 0:
		return rep, fmt.Errorf("%d of %d fixtures failed", failed, len(runs))
	}
	return rep, nil
}

// viewerItems are the summaries of res's open items waiting on viewer.
func viewerItems(res extract.Result, viewer string) []string {
	var out []string
	for _, it := range res.Items {
		if it.State == "open" && slices.ContainsFunc(it.WaitingOn, func(p extract.PersonOut) bool { return p.ID == viewer }) {
			out = append(out, it.Summary)
		}
	}
	return out
}

// readyItems are the summaries of res's open items that call for a task in
// Ready: waiting on someone else, and requested by viewer, assigned to them
// with no other assignee owing it, or in a conversation they care about.
func readyItems(res extract.Result, viewer string, cares bool) []string {
	is := func(p extract.PersonOut) bool { return p.ID == viewer }
	var out []string
	for _, it := range res.Items {
		if it.State != "open" || len(it.WaitingOn) == 0 || slices.ContainsFunc(it.WaitingOn, is) {
			continue
		}
		otherAssignee := slices.ContainsFunc(it.WaitingOn, func(p extract.PersonOut) bool {
			return slices.ContainsFunc(it.Assignees, func(a extract.PersonOut) bool { return a.ID == p.ID })
		})
		if is(it.Requester) || (slices.ContainsFunc(it.Assignees, is) && !otherAssignee) || cares {
			out = append(out, it.Summary)
		}
	}
	return out
}

// cares stands in for the conversation's Cares fact: a 1:1 DM. A conversation
// the viewer follows in the loop also cares, which a fixture does not record.
func cares(f Fixture) bool { return f.ChannelType == "im" }

func scoreTasks(results []TaskResult, pred func(TaskResult) (bool, []string)) TaskScore {
	s := TaskScore{Fixtures: len(results), FalsePositives: map[string]int{}, FalseNegatives: map[string]int{}}
	items := 0
	for _, r := range results {
		p, its := pred(r)
		switch {
		case p && r.Expect.Task:
			s.TP++
		case p:
			s.FP++
			s.FalsePositives[r.Expect.Class]++
		case r.Expect.Task:
			s.FN++
			s.FalseNegatives[r.Expect.Class]++
		default:
			s.TN++
		}
		if p {
			items += len(its)
		}
	}
	s.Precision = ratio(s.TP, s.TP+s.FP)
	s.Recall = ratio(s.TP, s.TP+s.FN)
	s.ViewerItemsPerTask = ratio(items, s.TP+s.FP)
	return s
}

func ratio(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}
