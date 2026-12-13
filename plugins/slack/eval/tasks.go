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

// TaskScore is how well the extraction says whether a conversation gets a
// task: a fixture is predicted a task when an open item waits on the viewer,
// the only Slack item that opens one.
type TaskScore struct {
	Fixtures  int     `json:"fixtures"`
	TP        int     `json:"tp"`
	FP        int     `json:"fp"`
	FN        int     `json:"fn"`
	TN        int     `json:"tn"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	// ViewerItemsPerTask is the mean count of open items waiting on the viewer over the fixtures predicted a task.
	ViewerItemsPerTask float64        `json:"viewer_items_per_task"`
	FalsePositives     map[string]int `json:"false_positives"`
	FalseNegatives     map[string]int `json:"false_negatives"`
	Failed             int            `json:"failed"`
	// SpentUSD is what this run spent; a cached answer costs it nothing.
	SpentUSD float64 `json:"spent_usd"`
	// Extractor is what the calls behind the answers cost, cached ones included.
	Extractor PassUsage `json:"extractor"`
}

type TaskResult struct {
	ID          string   `json:"id"`
	Expect      Expect   `json:"expect"`
	Predicted   bool     `json:"predicted"`
	ViewerItems []string `json:"viewer_items"`
	// Call is what the extraction call cost.
	Call Call `json:"call"`
}

// TasksFile is what RunTasks writes to <out>/<label>/tasks.json.
type TasksFile struct {
	Score    TaskScore    `json:"score"`
	Fixtures []TaskResult `json:"fixtures"`
}

type TasksReport struct {
	Score TaskScore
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
		sc, _ := stageSidecar(es.path)
		tr := TaskResult{ID: fr.f.ID, Expect: *fr.f.Expect, ViewerItems: viewerItems(res, v.ID), Call: sc.Call}
		tr.Predicted = len(tr.ViewerItems) > 0
		mu.Lock()
		results = append(results, tr)
		mu.Unlock()
		return fmt.Sprintf("expect=%t predicted=%t class=%s", tr.Expect.Task, tr.Predicted, tr.Expect.Class), nil
	})
	spent, stopped := r.budget.state()
	rep := TasksReport{Score: scoreTasks(results)}
	rep.Score.Failed, rep.Score.SpentUSD = failed, spent
	if err != nil {
		return rep, err
	}
	slices.SortFunc(results, func(a, b TaskResult) int { return strings.Compare(a.ID, b.ID) })
	if err := writeJSON(filepath.Join(r.o.Out, r.o.Label, "tasks.json"), TasksFile{Score: rep.Score, Fixtures: results}); err != nil {
		return rep, err
	}
	u := rep.Score.Extractor
	fmt.Fprintf(r.o.Log, "%s: $%.2f spent, precision %.2f, recall %.2f, %d failed\n", r.o.Label, spent, rep.Score.Precision, rep.Score.Recall, failed)
	fmt.Fprintf(r.o.Log, "%s: %d calls, $%.4f in all; per call mean $%.4f, p50 $%.4f, p90 $%.4f, p99 $%.4f, max $%.4f; cache read %.0f and written %.0f tokens a call\n",
		r.o.Label, u.Conversations, u.Total.CostUSD, u.Mean.CostUSD, u.PerCall.P50, u.PerCall.P90, u.PerCall.P99, u.PerCall.Max,
		u.Mean.CacheReadTokens, u.Mean.CacheWriteTokens)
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

func scoreTasks(results []TaskResult) TaskScore {
	s := TaskScore{Fixtures: len(results), FalsePositives: map[string]int{}, FalseNegatives: map[string]int{}}
	items := 0
	for _, r := range results {
		switch {
		case r.Predicted && r.Expect.Task:
			s.TP++
		case r.Predicted:
			s.FP++
			s.FalsePositives[r.Expect.Class]++
		case r.Expect.Task:
			s.FN++
			s.FalseNegatives[r.Expect.Class]++
		default:
			s.TN++
		}
		if r.Predicted {
			items += len(r.ViewerItems)
		}
	}
	calls := make([]Call, len(results))
	for i, r := range results {
		calls[i] = r.Call
	}
	s.Extractor = usageOf(calls)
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
