package source_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wloophq/wloop/pkg/plugin"
	"github.com/wloophq/wloop/pkg/plugin/source"
	"github.com/wloophq/wloop/pkg/plugin/source/sourcetest"
)

// sizedHost keeps the unit keys of each Report call, refusing the units of
// refuse, and answers QueryItems and Tasks with answer bytes.
type sizedHost struct {
	recorder
	mu     sync.Mutex
	calls  [][]string
	refuse string
	answer int
}

func (h *sizedHost) Report(_ context.Context, snaps []source.Snapshot) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var keys []string
	var errs []error
	for _, s := range snaps {
		if s.Unit.Key == h.refuse {
			errs = append(errs, fmt.Errorf("unit %s refused", s.Unit.Key))
			continue
		}
		keys = append(keys, s.Unit.Key)
	}
	h.calls = append(h.calls, keys)
	return errors.Join(errs...)
}

func (h *sizedHost) QueryItems(context.Context, source.ItemQuery) ([]source.Item, error) {
	return []source.Item{{ID: "i1", Unit: pr, Summary: strings.Repeat("x", h.answer)}}, nil
}

func (h *sizedHost) Tasks(context.Context, []plugin.Unit) ([]source.Task, error) {
	return []source.Task{{ID: "t1", Title: strings.Repeat("x", h.answer)}}, nil
}

func (h *sizedHost) Books(context.Context, []plugin.Unit) ([]source.Book, error) { return nil, nil }
func (h *sizedHost) RoundState(context.Context, plugin.Unit) (source.RoundState, error) {
	return source.RoundState{}, nil
}
func (h *sizedHost) Workspaces(context.Context, string) (source.Listing, error) {
	return source.Listing{}, nil
}
func (h *sizedHost) Session(context.Context, string) (source.Session, error) {
	return source.Session{}, nil
}

func (h *sizedHost) reported() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Concat(h.calls...)
}

// sized are n snapshots whose data is about size bytes each, and their keys.
func sized(n, size int) ([]source.Snapshot, []string) {
	data := json.RawMessage(`"` + strings.Repeat("x", size) + `"`)
	snaps, keys := make([]source.Snapshot, n), make([]string, n)
	for i := range snaps {
		keys[i] = fmt.Sprintf("acme/api#%d", i+1)
		snaps[i] = source.Snapshot{Unit: plugin.Unit{Provider: "pulls", Key: keys[i]}, Rev: 1, Data: data}
	}
	return snaps, keys
}

func launchSized(t *testing.T, h *sizedHost) source.Host {
	t.Helper()
	stub := sourcetest.NewStub()
	sourcetest.Launch(t, "pulls", stub, source.Host{Reporter: h, Ledger: h, Reader: h})
	return stub.Host()
}

const mib = 1 << 20

func TestAnAnswerOfTheHostsMayBeOverTheRequestLimit(t *testing.T) {
	host := launchSized(t, &sizedHost{answer: 6 * mib})
	its, err := host.QueryItems(t.Context(), source.ItemQuery{})
	if err != nil || len(its) != 1 || len(its[0].Summary) != 6*mib {
		t.Errorf("QueryItems: %d items, %v", len(its), err)
	}
	ts, err := host.Tasks(t.Context(), []plugin.Unit{pr})
	if err != nil || len(ts) != 1 || len(ts[0].Title) != 6*mib {
		t.Errorf("Tasks: %d tasks, %v", len(ts), err)
	}
}

func TestAReportOverTheRequestLimitReachesTheHostWhole(t *testing.T) {
	h := &sizedHost{}
	snaps, want := sized(120, 100<<10)
	if err := launchSized(t, h).Report(t.Context(), snaps); err != nil {
		t.Fatal(err)
	}
	if got := h.reported(); !slices.Equal(got, want) {
		t.Fatalf("the host got %d of %d units, or out of order", len(got), len(want))
	}
}

func TestASnapshotOverTheRequestLimitIsNamedAndTheOthersLand(t *testing.T) {
	h := &sizedHost{}
	snaps, want := sized(3, 10)
	snaps[1].Data = json.RawMessage(`"` + strings.Repeat("x", 5*mib) + `"`)
	err := launchSized(t, h).Report(t.Context(), snaps)
	if err == nil || !strings.Contains(err.Error(), want[1]) {
		t.Fatalf("got %v, want an error naming %s", err, want[1])
	}
	if got := h.reported(); !slices.Equal(got, []string{want[0], want[2]}) {
		t.Fatalf("the host got %v", got)
	}
}

func TestASnapshotTheHostRefusesHoldsNoOtherBack(t *testing.T) {
	snaps, want := sized(60, 100<<10)
	h := &sizedHost{refuse: want[0]}
	err := launchSized(t, h).Report(t.Context(), snaps)
	if err == nil || !strings.Contains(err.Error(), want[0]+" refused") {
		t.Fatalf("got %v, want the refusal", err)
	}
	if got := h.reported(); !slices.Equal(got, want[1:]) {
		t.Fatalf("the host got %d units, want the %d it does not refuse", len(got), len(want)-1)
	}
}
