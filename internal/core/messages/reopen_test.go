package messages_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/core/gates"
	coreitems "github.com/wloophq/wloop/internal/core/items"
	"github.com/wloophq/wloop/internal/core/messages"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// closedBeforeItsDecision asks proposal 4 on u and approves its gate, then reconciles as the proposal reads
// accepted before the decision runs, which closes its message. It returns the approved gate.
func closedBeforeItsDecision(t *testing.T, r *rig, u unit.Unit) gate.Gate {
	t.Helper()
	ctx := context.Background()
	r.ledger.proposals = []coreitems.Proposal{{ID: 4, Unit: u, Item: "gone", Op: items.Op{Op: items.OpResolve, Item: "gone"}, State: coreitems.ProposalOpen}}
	if err := r.svc.ReconcileProposals(ctx); err != nil {
		t.Fatal(err)
	}
	m := r.only(t)
	g, err := r.gateStore.Resolve(ctx, r.gateOf(t, m).ID, gates.Resolution{Status: gate.Approved, Intent: "approve", By: task.ActorPerson})
	if err != nil {
		t.Fatal(err)
	}
	r.ledger.proposals[0].State = coreitems.ProposalAccepted
	if err := r.svc.ReconcileProposals(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.message(t, m.ID); got.Open() {
		t.Fatalf("message %+v", got)
	}
	return g
}

// refuse decides approved gate g, which the ledger refuses, then reads proposal 4 open again, as its new gate holds it.
func refuse(t *testing.T, r *rig, g gate.Gate) {
	t.Helper()
	r.ledger.refused = []coreitems.Refused{{Reason: `unknown "gone"`}}
	if err := r.svc.Decide(context.Background(), g); !errors.Is(err, messages.ErrNotApplied) {
		t.Fatalf("deciding a refused accept: %v", err)
	}
	r.ledger.proposals[0].State = coreitems.ProposalOpen
}

// proposalGate is the one open proposal gate, failing t when there is not exactly one.
func (r *rig) proposalGate(t *testing.T) gate.Gate {
	t.Helper()
	open := r.openGates(t, gate.KindProposal)
	if len(open) != 1 || open[0].Subject != gate.ProposalSubject(4) {
		t.Fatalf("open proposal gates %+v", open)
	}
	return open[0]
}

// holdsLive fails t unless task id is open and holds u.
func (r *rig) holdsLive(t *testing.T, id task.ID, u unit.Unit) {
	t.Helper()
	e, err := r.tasks.Task(context.Background(), id)
	if ended, _ := coretasks.Ended(e, err); ended || !slices.Contains(e.Units, u) {
		t.Fatalf("task %s: %+v %v, want it open and holding %s", id, e, err, u)
	}
}

func (r *rig) reconcileProposals(t *testing.T, times int) {
	t.Helper()
	for range times {
		if err := r.svc.ReconcileProposals(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARefusedAcceptReopensOnTheTaskItWaitedOn(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	earlier, err := r.tasks.Open(ctx, coretasks.OpenRequest{Title: "an earlier task"})
	if err != nil {
		t.Fatal(err)
	}
	r.clock.advance(time.Minute)
	g := closedBeforeItsDecision(t, r, r7)
	// Another open task now holds r7, ahead of the one the gate waited on.
	earlier, err = r.taskStore.Task(ctx, earlier.ID)
	if err != nil {
		t.Fatal(err)
	}
	earlier.Units = append(earlier.Units, r7)
	if err := r.taskStore.Apply(ctx, []task.Change{{Op: task.OpUpdate, Task: earlier}}); err != nil {
		t.Fatal(err)
	}
	refuse(t, r, g)
	r.reconcileProposals(t, 1)
	if got := r.proposalGate(t); got.Task != g.Task {
		t.Fatalf("the proposal waits on task %s, want %s, which it waited on", got.Task, g.Task)
	}
}

func TestARefusedAcceptReopensOffATaskThatEnded(t *testing.T) {
	r := newRig(t)
	g := closedBeforeItsDecision(t, r, r7)
	if err := r.tasks.Close(context.Background(), g.Task, task.CategoryDone); err != nil {
		t.Fatal(err)
	}
	refuse(t, r, g)
	r.reconcileProposals(t, 1)
	got := r.proposalGate(t)
	if got.Task == g.Task {
		t.Fatalf("the proposal waits on task %s, which ended", got.Task)
	}
	r.holdsLive(t, got.Task, r7)
}

func TestARefusedProposalsGateMovesOffATaskThatEndsLater(t *testing.T) {
	r := newRig(t)
	g := closedBeforeItsDecision(t, r, r7)
	refuse(t, r, g)
	reopened := r.proposalGate(t)
	if err := r.tasks.Close(context.Background(), reopened.Task, task.CategoryDone); err != nil {
		t.Fatal(err)
	}
	r.reconcileProposals(t, 1)
	moved := r.proposalGate(t)
	if moved.ID == reopened.ID || moved.Task == reopened.Task {
		t.Fatalf("the gate %+v stayed on its ended task", moved)
	}
	r.holdsLive(t, moved.Task, r7)
	if moved.Name != reopened.Name || moved.Text != reopened.Text {
		t.Fatalf("moved %+v from %+v", moved, reopened)
	}
	r.reconcileProposals(t, 2)
	if again := r.proposalGate(t); again.ID != moved.ID {
		t.Fatalf("the gate moved again: %+v", again)
	}
}

func TestADecisionReplayedOnAProposalWhoseGateEndedWithItsTaskMovesTheGate(t *testing.T) {
	r := newRig(t)
	g := closedBeforeItsDecision(t, r, r7)
	refuse(t, r, g)
	reopened := r.proposalGate(t)
	if err := r.tasks.Close(context.Background(), reopened.Task, task.CategoryDone); err != nil {
		t.Fatal(err)
	}
	refuse(t, r, g)
	moved := r.proposalGate(t)
	if moved.ID == reopened.ID {
		t.Fatalf("the gate %+v stayed on its ended task", moved)
	}
	r.holdsLive(t, moved.Task, r7)
}

// droppedOwnTask makes a task r7's own, as the plugin keys r7's items on it, and opens it.
func droppedOwnTask(t *testing.T, r *rig) task.ID {
	t.Helper()
	r.items.byUnit[r7] = []items.Item{{ID: "i1", Unit: r7, TaskKey: r7.String()}}
	e, err := r.tasks.Open(context.Background(), coretasks.OpenRequest{Title: "acme/api#7", Unit: &r7})
	if err != nil {
		t.Fatal(err)
	}
	return e.ID
}

func TestAProposalOnAUnitWhoseOwnTaskIDroppedWaitsThereWithoutChurn(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	own := droppedOwnTask(t, r)
	g := closedBeforeItsDecision(t, r, r7)
	if g.Task != own {
		t.Fatalf("the gate is on %s, want r7's own task %s", g.Task, own)
	}
	if err := r.tasks.Close(ctx, own, task.CategoryDropped); err != nil {
		t.Fatal(err)
	}
	refuse(t, r, g)
	first := r.proposalGate(t)
	r.reconcileProposals(t, 3)
	if got := r.proposalGate(t); got.ID != first.ID || got.Task != own {
		t.Fatalf("the gate %+v, want %+v left on the dropped own task", got, first)
	}
	if e, _ := r.tasks.Task(ctx, own); e.Category != task.CategoryDropped {
		t.Fatalf("the own task %+v, want it still dropped", e)
	}
}

func TestAMessageGateOnAUnitWhoseOwnTaskIDroppedIsNotReopenedEachReconcile(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	own := droppedOwnTask(t, r)
	r.ledger.proposals = []coreitems.Proposal{{ID: 4, Unit: r7, Item: "i1", Op: items.Op{Op: items.OpResolve, Item: "i1"}, State: coreitems.ProposalOpen}}
	r.reconcileProposals(t, 1)
	m := r.only(t)
	if err := r.tasks.Close(ctx, own, task.CategoryDropped); err != nil {
		t.Fatal(err)
	}
	r.reconcileProposals(t, 1)
	first := r.gateOf(t, m)
	r.reconcileProposals(t, 3)
	if got := r.gateOf(t, m); got.ID != first.ID || got.Status != gate.Open {
		t.Fatalf("the gate %+v, want %+v left open", got, first)
	}
}

func TestARefusedProposalOnATaskThatEndedOpensNoGate(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	e, err := r.tasks.Open(ctx, coretasks.OpenRequest{Title: "a captured task"})
	if err != nil {
		t.Fatal(err)
	}
	g := closedBeforeItsDecision(t, r, task.UnitOf(e.ID))
	if g.Task != e.ID {
		t.Fatalf("the gate is on %s, want the task %s", g.Task, e.ID)
	}
	if err := r.tasks.Close(ctx, e.ID, task.CategoryDone); err != nil {
		t.Fatal(err)
	}
	refuse(t, r, g)
	r.reconcileProposals(t, 2)
	if open := r.openGates(t, gate.KindProposal); len(open) != 0 {
		t.Fatalf("open proposal gates %+v on the ended task", open)
	}
}
