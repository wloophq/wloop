package automation

import (
	"context"
	"errors"
	"time"

	"github.com/wloophq/wloop/internal/core/gates"
	"github.com/wloophq/wloop/internal/core/port"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
	"github.com/wloophq/wloop/internal/domain/workflow"
)

// ErrUnitGone is what Units.Facts returns, wrapped or not, for a unit that
// no longer exists: an event of that unit is passed instead of held.
var ErrUnitGone = errors.New("unit gone")

// Locker is the loop lock a sweep takes to act on its plan, given up on
// when the sweep's context ends; lock.Mutex is one.
type Locker interface {
	LockContext(ctx context.Context) error
	Unlock()
}

// Units is a unit provider: the units it holds and each unit's facts.
type Units interface {
	List(ctx context.Context, p unit.ProviderID) ([]unit.Unit, error)
	Facts(ctx context.Context, u unit.Unit) (workflow.Facts, error)
}

// Preparer is a capability of the engine's Keep: it runs fn with the
// context one pass of reads goes through, such as a pass over every unit
// whose reads of the store the facts share, in one snapshot of the store,
// which a write made during fn does not move. Prepare runs fn once, unless
// it fails before. Sweep evaluates in one pass and judges the withdrawals in
// others.
type Preparer interface {
	Prepare(ctx context.Context, fn func(ctx context.Context) error) error
}

// Refresher is a capability of the engine's Keep: the provider's own writes
// (keeping idle periods, registering terminals, census marks), run by Sweep
// only, before Evaluate.
type Refresher interface {
	Refresh(ctx context.Context) error
}

// Settler is a capability of the engine's Keep: planning bookkeeping, run by
// an applying Sweep only, after the steps.
type Settler interface {
	Settle(ctx context.Context, st State) error
}

// State is the sweep's round state, opaque to the engine.
type State interface {
	Save(ctx context.Context) error
}

type StateLoader interface {
	Load(ctx context.Context) (State, error)
}

// Gainer is a capability of the engine's Keep: what acting on a unit frees,
// read for items only.
type Gainer interface {
	Gain(ctx context.Context, u unit.Unit) (workflow.Gain, error)
}

// Owner is a capability of the engine's Keep: the units of work a subject
// belongs to, whose timelines show the steps run on it. None keeps them on
// the subject.
type Owner interface {
	Owners(ctx context.Context, u unit.Unit) ([]unit.Unit, error)
}

// Revisioner is an optional capability of Units: the rev of each unit's
// last report from its source, which grows with every change the source
// reports; a unit with none is absent. The engine reads a unit's rev before
// its facts, and an item planned on them whose unit was reported again runs
// only when it still holds on the current facts.
type Revisioner interface {
	Revs(ctx context.Context, units []unit.Unit) (map[unit.Unit]uint64, error)
}

// Seener is a capability of the engine's Keep: the generation of the
// workspace snapshot its facts came from.
type Seener interface {
	Seen() port.Generation
}

// Dueer is an optional capability of Units: the provider's own next deadline.
type Dueer interface {
	Due() time.Time
}

// Events are the durable events event workflows read, and each workflow's cursor.
type Events interface {
	Since(ctx context.Context, cursor int64, kinds []string) ([]workflow.Event, error)
	Head(ctx context.Context) (int64, error)
	Cursor(ctx context.Context, workflow string) (cursor int64, lastFire time.Time, ok bool, err error)
	Advance(ctx context.Context, workflow string, cursor int64, lastFire time.Time) error
}

type CheckOpts struct {
	Observe bool
	ByHand  bool
}

type RunOpts struct {
	Guidance          string
	ByHand, Confirmed bool
}

// Steps run the builtin steps a workflow names.
type Steps interface {
	// Check is pure: no store write, no note, no brief request, no network.
	Check(ctx context.Context, st workflow.Step, u unit.Unit, why workflow.Why, o CheckOpts) (refusal string, err error)
	// Note writes what a refusal records (brief request and brief_waiting;
	// round_held and MarkUnread on a cap's first hit; the daily fetch); an
	// applying Sweep only.
	Note(ctx context.Context, st workflow.Step, u unit.Unit, why workflow.Why, refusal string) error
	// Run must be idempotent per item key: a retry runs the item's steps from the first.
	Run(ctx context.Context, st workflow.Step, u unit.Unit, why workflow.Why, o RunOpts) (detail string, err error)
	// Dismiss writes the step's "handled until something new" records and its event.
	Dismiss(ctx context.Context, st workflow.Step, u unit.Unit, why workflow.Why) error
}

// GuidedSteps are Steps that tell whether a step's turn is handed the
// guidance kept for its unit. Only an item with such a step runs early when
// guidance is kept, and takes that guidance.
type GuidedSteps interface {
	HandsGuidance(st workflow.Step, p unit.ProviderID) bool
}

// Refused is a guard refusing at run time: the item is blocked and
// re-evaluated, its attempts untouched.
type Refused struct{ Reason string }

func (r Refused) Error() string { return r.Reason }

// Moot is a guard refusing for good, at check or at run time: the item's
// subject is gone or its step can never run on it again. The item leaves the
// plan, a stored one with a workflow_dropped event that records the reason,
// and no run is recorded, so the item comes back only if its unit matches
// again on facts the guard passes.
type Moot struct{ Reason string }

func (m Moot) Error() string { return m.Reason }

// Held is a guard refusing until a hold ends on its own: the item is skipped
// with the reason, and the sweep is due again by Until; a zero Until is a
// hold no time ends, checked again on each sweep.
type Held struct {
	Reason string
	Until  time.Time
}

func (h Held) Error() string { return h.Reason }

// Transient is a failure worth retrying (manager unreachable, context ended,
// GitHub budget): attempts untouched.
type Transient struct{ Err error }

func (t Transient) Error() string {
	if t.Err == nil {
		return "transient failure"
	}
	return t.Err.Error()
}

func (t Transient) Unwrap() error { return t.Err }

// Deferred is a step started asynchronously: the item stays pending until a
// later Run returns done.
type Deferred struct{ Reason string }

func (d Deferred) Error() string { return d.Reason }

// Marks are what a unit's triggers already handled, by mark name, which a
// workflow's handled() reads.
type Marks interface {
	Marks(ctx context.Context, u unit.Unit) (map[string]string, error)
}

// Ledger stores the plan and the runs. Recording a done or dismissed run
// also sets the item's Marks on its unit, in the same write.
type Ledger interface {
	// Save replaces the items of p's workflows, leaving out, in the same
	// write, an item whose key is done or dismissed: a writer that planned
	// before a run or a dismiss never brings the item back. It notes
	// TopicPending only when the pending set changes.
	Save(ctx context.Context, p PlanWrite, evs ...port.Event) error
	Items(ctx context.Context, f Filter) ([]workflow.Item, error)
	Run(ctx context.Context, k workflow.Key) (workflow.Run, bool, error)
	Record(ctx context.Context, r workflow.Run, it workflow.Item, evs ...port.Event) error
	Count(ctx context.Context, workflow string, since time.Time, u *unit.Unit) (int, error)
}

type PlanWrite struct {
	Workflows []string
	Items     []workflow.Item
}

type Filter struct {
	Workflow string
	// Workflows keeps the items of any of them; none keeps every workflow's.
	Workflows []string
	Provider  unit.ProviderID
	Unit      *unit.Unit
	Decisions []workflow.Decision
	ID        string
}

// Withdrawals are the open drafts a workflow proposed, which the sweep
// withdraws when the workflow's [drafts.withdraw] when matches one, or when the
// workflow is no longer loaded; never those of a disabled plugin's units.
type Withdrawals interface {
	// Any says whether a workflow's draft is still proposed.
	Any(ctx context.Context) (bool, error)
	// Proposed are the proposed drafts of workflow; "" lists every
	// workflow's.
	Proposed(ctx context.Context, workflow string) ([]ProposedDraft, error)
	// Withdraw discards the draft, Reason reason; a draft no longer open is
	// left as it is.
	Withdraw(ctx context.Context, id int64, reason string) error
}

// ProposedDraft is an open draft a workflow proposed: the subject it was
// proposed on and the draft slot's facts ("draft.person_waited", ...).
type ProposedDraft struct {
	ID       int64
	Workflow string
	Subject  unit.Unit
	Facts    workflow.Facts
}

// Guidance is the user's stored guidance for a unit's next turn.
type Guidance interface {
	Peek(ctx context.Context, u unit.Unit) (string, error)
	Take(ctx context.Context, u unit.Unit) (string, error)
	// Keep stores guidance a run took and did not use, unless newer guidance is stored.
	Keep(ctx context.Context, u unit.Unit, guidance string) error
}

// Pause holds every unit when On, else the units of the repositories in
// Repos.
type Pause struct {
	On    bool
	Repos []string // owner/repo
}

// Gates are the plan gates the pending items wait on, each naming its
// item's id as its Subject, and the step gates a workflow's gate.open
// opened, naming the workflow: the gates service, which alone resolves them.
type Gates interface {
	Open(ctx context.Context, g gate.Gate, p gates.Policy) (gate.Gate, error)
	Supersede(ctx context.Context, id int64, by task.Actor) error
	Withdraw(ctx context.Context, id int64, reason string) error
	Where(ctx context.Context, q gates.Query) ([]gate.Gate, error)
}
