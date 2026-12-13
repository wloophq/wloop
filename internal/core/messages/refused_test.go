package messages_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/wloophq/wloop/internal/core/gates"
	coreitems "github.com/wloophq/wloop/internal/core/items"
	"github.com/wloophq/wloop/internal/core/messages"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
)

func TestARefusedAcceptThatAReconcileReadsDecidedStaysOpen(t *testing.T) {
	for _, c := range []struct {
		name string
		// done is whether the reconcile is done before the proposal's gate opens again; else it goes on once
		// the decision returned.
		done bool
	}{{"the reconcile is done before the gate opens again", true}, {"the reconcile goes on after the decision", false}} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			ctx := context.Background()
			ledger := &refusingLedger{r: r, p: coreitems.Proposal{ID: 4, Unit: r7, Item: "gone", Op: items.Op{Op: items.OpResolve, Unit: r7, Item: "gone"}}}
			r.svc.Ledger = ledger
			if err := r.svc.ReconcileProposals(ctx); err != nil {
				t.Fatal(err)
			}
			m := r.only(t)
			g, err := r.gateStore.Resolve(ctx, r.gateOf(t, m).ID, gates.Resolution{Status: gate.Approved, Intent: "approve", By: task.ActorPerson})
			if err != nil {
				t.Fatal(err)
			}
			ledger.read, ledger.goOn = make(chan struct{}), make(chan struct{})
			hook := &reconcilingOnReopen{serviceGates: serviceGates{r.gates, r.gateStore}, svc: r.svc, ledger: ledger, wait: c.done}
			t.Cleanup(func() { _ = hook.finish() })
			r.svc.Gates = hook
			if err := r.svc.Decide(context.WithValue(ctx, deciderKey{}, true), g); !errors.Is(err, messages.ErrNotApplied) {
				t.Fatalf("deciding a refused accept: %v", err)
			}
			if err := hook.finish(); err != nil {
				t.Fatalf("the reconcile that read the proposal decided: %v", err)
			}
			if err := r.svc.ReconcileProposals(ctx); err != nil {
				t.Fatal(err)
			}
			if got := r.message(t, m.ID); !got.Open() {
				t.Fatalf("message %+v", got)
			}
			open := r.openGates(t, gate.KindProposal)
			if len(open) != 1 || open[0].Subject != subject(m) || open[0].ID == g.ID {
				t.Fatalf("open gates %+v", open)
			}
			if ended, err := coretasks.Ended(r.tasks.Task(ctx, open[0].Task)); err != nil || ended {
				t.Fatalf("the gate's task %s ended: %v %v", open[0].Task, ended, err)
			}
			if ps, err := ledger.Proposals(ctx, coreitems.ProposalOpen); err != nil || len(ps) != 1 {
				t.Fatalf("open proposals %+v %v", ps, err)
			}
		})
	}
}

// refusingLedger holds proposal p, which it refuses to accept, in the state of its newest gate not superseded, as
// the store reads it. When read is set, a reconciler's read closes it and waits for goOn.
type refusingLedger struct {
	r          *rig
	p          coreitems.Proposal
	read, goOn chan struct{}
	once       sync.Once
}

func (l *refusingLedger) Proposals(ctx context.Context, st coreitems.ProposalState) ([]coreitems.Proposal, error) {
	all, err := l.r.gateStore.Where(ctx, gates.Query{Kind: gate.KindProposal, Unit: l.p.Unit, Statuses: []gate.Status{gate.Open,
		gate.Approved, gate.Rejected, gate.Dismissed}})
	if err != nil {
		return nil, err
	}
	p := l.p
	p.State = coreitems.ProposalOpen
	for _, g := range all {
		if !l.decides(ctx, g) {
			continue
		}
		p.State = map[gate.Status]coreitems.ProposalState{gate.Open: coreitems.ProposalOpen, gate.Approved: coreitems.ProposalAccepted,
			gate.Rejected: coreitems.ProposalRejected, gate.Dismissed: coreitems.ProposalRejected}[g.Status]
	}
	if l.read != nil && ctx.Value(reconcilerKey{}) != nil {
		l.once.Do(func() {
			close(l.read)
			<-l.goOn
		})
	}
	if st != "" && p.State != st {
		return nil, nil
	}
	return []coreitems.Proposal{p}, nil
}

// decides says whether g is a gate of p: on p itself, or on its message.
func (l *refusingLedger) decides(ctx context.Context, g gate.Gate) bool {
	if g.Subject == gate.ProposalSubject(l.p.ID) {
		return true
	}
	id, err := strconv.ParseInt(g.Subject, 10, 64)
	if err != nil {
		return false
	}
	m, ok, _ := l.r.msgs.Message(ctx, id)
	return ok && m.Origin.Proposal == l.p.ID
}

func (l *refusingLedger) Decide(_ context.Context, id int64, accept bool) (coreitems.Result, error) {
	if id != l.p.ID || !accept {
		return coreitems.Result{}, errors.New("unexpected decision")
	}
	return coreitems.Result{Refused: []coreitems.Refused{{Op: l.p.Op, Reason: `unknown "gone"`}}}, nil
}

// reconcilingOnReopen starts a reconcile on the decider's first read of the gates, after the ledger refused the
// accept and before the proposal's gate opens again, and waits for it to read the proposals; when wait is set, it
// lets the reconcile finish there too. Everything but the reconcile runs on the test's goroutine.
type reconcilingOnReopen struct {
	serviceGates
	svc        *messages.Service
	ledger     *refusingLedger
	wait       bool
	once       sync.Once
	reconciled chan error
	finished   bool
	err        error
}

func (h *reconcilingOnReopen) Where(ctx context.Context, q gates.Query) ([]gate.Gate, error) {
	if ctx.Value(deciderKey{}) != nil {
		h.once.Do(func() {
			h.reconciled = make(chan error, 1)
			go func() {
				h.reconciled <- h.svc.ReconcileProposals(context.WithValue(context.Background(), reconcilerKey{}, true))
			}()
			<-h.ledger.read
			if h.wait {
				h.finish()
			}
		})
	}
	return h.serviceGates.Where(ctx, q)
}

// finish lets the reconcile, if one started, go on, waits for it and returns its error.
func (h *reconcilingOnReopen) finish() error {
	if h.reconciled == nil || h.finished {
		return h.err
	}
	h.finished = true
	close(h.ledger.goOn)
	h.err = <-h.reconciled
	return h.err
}
