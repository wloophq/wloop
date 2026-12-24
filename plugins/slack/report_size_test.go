package slack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/wloophq/wloop/pkg/plugin"
	src "github.com/wloophq/wloop/pkg/plugin/source"
	"github.com/wloophq/wloop/pkg/plugin/source/sourcetest"
	dslack "github.com/wloophq/wloop/plugins/slack/domain"
	"github.com/wloophq/wloop/plugins/slack/host"
	"github.com/wloophq/wloop/plugins/slack/items"
	"github.com/wloophq/wloop/plugins/slack/unit"
)

// openThreads lists n threads with one open item each, whose summary is size bytes.
func (f *fixture) openThreads(t *testing.T, n, size int) []unit.Unit {
	t.Helper()
	us := make([]unit.Unit, n)
	for i := range us {
		us[i] = dslack.ThreadUnit(team, chan1, fmt.Sprintf("1700000000.%06d", i+1))
		f.host.Put(items.Item{ID: "i1", Unit: us[i], Kind: items.Request, Summary: strings.Repeat("x", size), Origin: unit.Anchor{Unit: us[i], Ref: "m:i1"},
			Requester: items.Person{Key: "slack:U0000000009"}, Basis: items.NoBasis, State: items.Open, Confidence: items.High,
			Provenance: items.Extracted, CreatedAt: monday, UpdatedAt: monday})
	}
	f.listed(t, us...)
	return us
}

func (f *fixture) cursor(t *testing.T) []unit.Unit {
	t.Helper()
	us, err := f.p.reports.reported(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return us
}

func unitsOf(reports [][]src.Snapshot) []unit.Unit {
	var out []unit.Unit
	for _, s := range slices.Concat(reports...) {
		out = append(out, unit.Of(s.Unit))
	}
	return out
}

func TestAReportLargerThanOneRequestReachesTheHost(t *testing.T) {
	f := newFactsFixture(t)
	us := f.openThreads(t, 500, 20<<10)
	stub := sourcetest.NewStub()
	sourcetest.Launch(t, "slack", stub, f.host.Src())
	f.p.host = host.Broker{Host: stub.Host()}
	f.report(t)
	if got := len(f.host.Snapshots()); got != len(us) {
		t.Fatalf("the host holds %d units of %d", got, len(us))
	}
	if !f.p.reports.loaded() || !slices.Equal(f.cursor(t), us) {
		t.Fatalf("loaded %v, cursor of %d units", f.p.reports.loaded(), len(f.cursor(t)))
	}
}

func TestAReportThatFailsMidwayResendsOnlyWhatTheHostDidNotAccept(t *testing.T) {
	f := newFactsFixture(t)
	us := f.openThreads(t, 2*reportChunk+1, 1)
	down := fmt.Errorf("%w: %w", src.ErrNoAnswer, src.ErrUnavailable)
	f.host.RefuseReport = func(snaps []src.Snapshot) error {
		if unit.Of(snaps[0].Unit) != us[0] {
			return down
		}
		return nil
	}
	if err := f.p.reports.flush(context.Background()); !errors.Is(err, src.ErrNoAnswer) {
		t.Fatalf("flush: %v", err)
	}
	accepted := unitsOf(f.host.Reports())
	if !slices.Equal(accepted, us[:reportChunk]) {
		t.Fatalf("the host accepted %d units, want the first %d", len(accepted), reportChunk)
	}
	if f.p.reports.loaded() || len(f.cursor(t)) != 0 {
		t.Fatal("a report that did not land whole counts as whole")
	}

	f.host.RefuseReport = nil
	f.now = f.now.Add(time.Minute)
	f.report(t)
	if resent := unitsOf(f.host.Reports())[len(accepted):]; !slices.Equal(resent, us[reportChunk:]) {
		t.Fatalf("resent %d units, want the %d not accepted", len(resent), len(us)-reportChunk)
	}
	if !f.p.reports.loaded() || !slices.Equal(f.cursor(t), us) {
		t.Fatalf("loaded %v, cursor of %d units", f.p.reports.loaded(), len(f.cursor(t)))
	}
}

func TestARefusedUnitHoldsNoOtherChunkBack(t *testing.T) {
	f := newFactsFixture(t)
	us := f.openThreads(t, reportChunk+1, 1)
	f.host.RefuseReport = func(snaps []src.Snapshot) error {
		if unit.Of(snaps[0].Unit) == us[0] {
			return errors.New("not a unit key")
		}
		return nil
	}
	if err := f.p.reports.flush(context.Background()); err == nil {
		t.Fatal("the refusal was lost")
	}
	if got := unitsOf(f.host.Reports()); !slices.Equal(got, us[reportChunk:]) {
		t.Fatalf("the host accepted %d units, want the last chunk's", len(got))
	}
	if f.p.reports.loaded() {
		t.Fatal("a report with a refusal counts as whole")
	}
}

func TestHealthNamesAReportThatFailsAndSinceWhen(t *testing.T) {
	f := newFactsFixture(t)
	f.openThreads(t, 1, 1)
	plug := &Plugin{p: f.p}
	health := func() sdk.Health {
		h, err := plug.Health(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	fail := func(ss []src.Snapshot) error { return errors.New("the store is full") }
	f.host.RefuseReport = fail
	_ = f.p.reports.flush(context.Background())
	since := f.now
	f.now = f.now.Add(time.Hour)
	_ = f.p.reports.flush(context.Background())
	if h := health(); h.Status != sdk.StatusLoading || !h.FailingSince.Equal(since) || !strings.Contains(h.Reason, "the store is full") {
		t.Fatalf("while the first report fails: %+v", h)
	}
	f.host.RefuseReport = nil
	f.report(t)
	if h := health(); h.Status == sdk.StatusLoading || !h.FailingSince.IsZero() {
		t.Fatalf("after the report landed: %+v", h)
	}
	f.host.RefuseReport = fail
	f.item(factsThread, "i9", items.Open, monday)
	f.listed(t, factsThread)
	_ = f.p.reports.flush(context.Background())
	if h := health(); h.Status != sdk.StatusDegraded || !h.FailingSince.Equal(f.now) || !strings.Contains(h.Reason, "the store is full") {
		t.Fatalf("while a later report fails: %+v", h)
	}
}
