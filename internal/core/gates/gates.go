package gates

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/wloophq/wloop/internal/core/port"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// RuleWindow is the Rule of a gate its passed Deadline resolved to its Default.
const RuleWindow = "window"

var (
	// ErrRefused is a resolution the gate does not accept: by an agent through
	// a session the user does not drive, by a plugin, by a rule the trusted
	// policy does not hold, or by a window that has not passed.
	ErrRefused = errors.New("the gate refuses the resolution")
	// ErrMoved is a pick of a draft at a rev its gate no longer waits on, a kind of ErrRefused: the resolver
	// saw another version of the draft.
	ErrMoved = errors.New("the draft is at another rev than the one picked")
	// ErrIntent is an intent the gate does not offer, or one gates.toml does
	// not declare for it.
	ErrIntent = errors.New("the gate offers no such intent")
	// ErrNoDef is a gate gates.toml does not declare, by name or by kind.
	ErrNoDef = errors.New("gates.toml declares no such gate")
)

// Def is a gate the profile's gates.toml declares: its kind, its words and
// its intents in the order clients offer them.
type Def struct {
	Name    string
	Kind    gate.Kind
	Label   string
	Intents []Intent
	// EndsTask is the category, done or dropped, a task opened only to hold gates ends in once the gate closes
	// with a status and none of its gates is open; a status it leaves out leaves the task open.
	EndsTask map[gate.Status]task.Category
	// ClosesWith is the intent, one that refuses the gate, the gate closes with once its task ends; "" leaves it
	// open.
	ClosesWith string
}

// Intent is what a gate is resolved with: the status gates.toml gives it,
// and whether it takes text.
type Intent struct {
	Name   string
	Status gate.Status
	Answer bool
}

// Profile is the gates the profile declares, as loaded at each call.
type Profile interface {
	Gate(name string) (Def, bool)
	FirstOf(k gate.Kind) (Def, bool)
}

// Decision is how an approval decides a gate: its Mode, a delay's Window,
// and Rule, the rule that decided, which a gate it releases records.
type Decision struct {
	Mode   gate.Mode
	Window time.Duration
	Rule   string
}

// Policy is a trusted approval: the profile's and the configuration's
// [gates.approval], never an agent's or a thread's text.
type Policy interface {
	Decide(ctx context.Context, g gate.Gate) (Decision, error)
}

// Tasks finds the task a gate's unit is on, and opens one when none is.
type Tasks interface {
	TasksOf(ctx context.Context, u unit.Unit) ([]task.Task, error)
	Open(ctx context.Context, r coretasks.OpenRequest) (task.Task, error)
}

// OwnTasks is optional on Tasks: the unit's own task, such as a pull request's, which a gate on the unit goes
// to whatever its state, reopened when it is done, and when the user dropped it where the profile brings a dropped
// unit task back (unit_task.reopen_dropped), so the unit keeps one task.
type OwnTasks interface {
	ReopenOwn(ctx context.Context, u unit.Unit) (task.ID, bool, error)
}

// HeldTasks is optional on Tasks: ends task id, one Tasks opened only to hold gates, into category c once its last
// gate closed; a task opened otherwise, or ended already, is left as it is.
type HeldTasks interface {
	EndHeld(ctx context.Context, id task.ID, c task.Category) error
}

// Events records the event a resolved step gate is, which workflows
// trigger on.
type Events interface {
	RecordEvents(ctx context.Context, evs ...port.Event) error
}

// Deps are what the service reads, writes and applies. Every consequence
// port is optional: a kind whose port is nil resolves with no consequence.
type Deps struct {
	Store   Store
	Reader  Reader
	Profile Profile
	// Tasks gives a gate the task of its unit; nil leaves it with none.
	Tasks Tasks
	// Policy decides a gate Open is given no policy for, and is the one a
	// resolution naming a rule is checked against; nil holds every gate.
	Policy Policy
	Clock  port.Clock

	Publisher Publisher
	Releaser  Releaser
	Deliverer Deliverer
	Decider   Decider
	Unblocker Unblocker
	// Events records a resolved step gate; nil records none.
	Events Events
	// Sessions says which sessions the user drives; nil refuses every agent.
	Sessions Sessions
	// Options report the draft an answer to a question picks, which ApproveOption approves before it answers
	// the question; nil approves none.
	Options Options

	Log func(format string, args ...any)
}

// Service opens the gates and is the only code that resolves one.
type Service struct {
	d Deps

	mu sync.Mutex
	// deciding are the question gates an option's approval decides now (ApproveOption): no other decision on
	// one of them runs until it ends.
	deciding map[int64]bool
	// running are the gates whose consequence runs now, which the tick does
	// not replay.
	running map[int64]bool
	// cut are the gates whose at-most-once consequence a stopped daemon cut.
	cut map[int64]gate.Gate
}

func New(d Deps) *Service {
	return &Service{d: d, running: map[int64]bool{}, cut: map[int64]gate.Gate{}, deciding: map[int64]bool{}}
}

// Cut are the resolved gates whose at-most-once consequence began and was
// cut by a daemon that stopped, so it may not have run, by ID.
func (s *Service) Cut() []gate.Gate {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Collect(maps.Values(s.cut))
	slices.SortFunc(out, func(a, b gate.Gate) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// claim marks gate id's consequence as running here; false when it runs already.
func (s *Service) claim(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Service) release(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, id)
}

func (s *Service) logf(format string, args ...any) {
	if s.d.Log != nil {
		s.d.Log(format, args...)
	}
}

// Open opens g under p, nil meaning the service's Policy. The gate takes
// its kind and intents from gates.toml: the gate g names, else the first of
// its kind. It takes the task of its unit, or a new capture task when no
// task holds it. A policy that releases it resolves it at once with its
// rule; a delay gives it a Deadline and the Default its approving intent; a
// dry_run rejects a draft gate and holds any other.
func (s *Service) Open(ctx context.Context, g gate.Gate, p Policy) (gate.Gate, error) {
	def, err := s.def(g)
	if err != nil {
		return gate.Gate{}, err
	}
	g.Name, g.Kind, g.Status = def.Name, def.Kind, gate.Open
	if len(g.Intents) == 0 {
		for _, in := range def.Intents {
			g.Intents = append(g.Intents, in.Name)
		}
	}
	if g.Task == "" {
		if g.Task, err = s.taskOf(ctx, g.Unit, cmp.Or(g.Text, def.Label)); err != nil {
			return gate.Gate{}, err
		}
	}
	dec := s.decide(ctx, g, cmp.Or(p, s.d.Policy))
	r, release := s.released(g, def, dec)
	if dec.Mode == gate.ModeDelay {
		approve, ok := statusIntent(g, def, gate.Approved)
		if !ok {
			return gate.Gate{}, fmt.Errorf("%w: gate %s has no approving intent for its window", ErrIntent, def.Name)
		}
		g.Deadline, g.Default = s.d.Clock.Now().Add(dec.Window), approve.Name
	}
	opened, err := s.d.Store.Open(ctx, g)
	if err != nil || !release {
		return opened, err
	}
	closed, err := s.close(ctx, opened, r)
	if errors.Is(err, errForQuestion) {
		return opened, nil
	}
	return closed, err
}

// Resolve closes open gate id with r. It accepts a person's intent, an
// agent's through a session the user drives, the Default of a gate whose Deadline passed with the rule
// window, and a rule the service's trusted Policy holds for the gate now, but
// for a draft a question pins, which only the pick approves; it refuses
// anything else, an unattended agent's or a plugin's above all. Status comes from
// the intent's declaration in gates.toml. It then applies the one
// consequence the gate's kind names.
func (s *Service) Resolve(ctx context.Context, id int64, r Resolution) error {
	if s.isDeciding(id) {
		return fmt.Errorf("%w: question gate %d is being decided", ErrResolved, id)
	}
	if done, err := s.resolveOption(ctx, id, r); done || err != nil {
		return err
	}
	if done, err := s.resolvePinned(ctx, id, r); done || err != nil {
		return err
	}
	_, err := s.resolve(ctx, id, r, s.d.Clock.Now())
	return err
}

// resolveOption approves, through ApproveOption, the draft that r's answer to open question gate id picks,
// and answers the question with it; done is false when r picks no draft, or when ApproveOption refuses it
// before resolving anything, so the answer resolves the question as any answer does.
func (s *Service) resolveOption(ctx context.Context, id int64, r Resolution) (done bool, err error) {
	if s.d.Options == nil || r.Rule != "" || r.By != task.ActorPerson && r.By != task.ActorAgent {
		return false, nil
	}
	q, err := s.d.Reader.Get(ctx, id)
	if err != nil || q.Kind != gate.KindQuestion || q.Status != gate.Open {
		return false, err
	}
	if s.answers(ctx, q, r) != nil {
		return false, nil
	}
	drafted, rev, ok, err := s.d.Options.OptionDraft(ctx, q, r)
	if err != nil || !ok {
		return false, err
	}
	err = s.ApproveOption(ctx, q, r, drafted, rev)
	if errors.Is(err, ErrRefused) {
		if now, gerr := s.d.Reader.Get(ctx, id); gerr == nil && now.Status == gate.Open {
			s.logf("gate %d: the option's draft gate %d is not approved (%v); the answer resolves the question alone", id, drafted.ID, err)
			return false, nil
		}
	}
	return true, err
}

// resolvePinned answers, as a pick of the option that pins it, the open question whose message pins the draft of
// draft gate id, when r approves that draft at the rev it waits on, which its resolver saw: a question is one
// decision, so approving a draft it pins, by any route, is picking its option, which approves the draft
// (ApproveOption) and answers the question, whose other options' drafts are then withdrawn. done is false
// for any other resolution, and when no open question pins the draft.
func (s *Service) resolvePinned(ctx context.Context, id int64, r Resolution) (done bool, err error) {
	if s.d.Options == nil || r.Rule != "" || r.By != task.ActorPerson && r.By != task.ActorAgent {
		return false, nil
	}
	g, err := s.d.Reader.Get(ctx, id)
	if err != nil || g.Kind != gate.KindDraft || g.Status != gate.Open {
		return false, err
	}
	def, err := s.def(g)
	if err != nil {
		return false, nil
	}
	if rs, err := withStatus(g, def, r); err != nil || rs.Status != gate.Approved {
		return false, nil
	}
	q, answer, _, ok, err := s.d.Options.Pinning(ctx, g)
	switch {
	case err != nil || !ok:
		return false, err
	case q.ID == 0:
		return true, fmt.Errorf("%w: a question about to open decides draft gate %d: answer it once it opens", ErrRefused, id)
	}
	qdef, err := s.def(q)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(qdef.Intents, func(in Intent) bool { return in.Answer && slices.Contains(q.Intents, in.Name) })
	if i < 0 {
		return false, fmt.Errorf("%w: question gate %d takes no answer that picks the option pinning draft gate %d", ErrIntent, q.ID, id)
	}
	pick := Resolution{Intent: qdef.Intents[i].Name, Answer: answer, By: r.By, Session: r.Session}
	s.logf("gate %d: approving its draft picks the option of question gate %d that pins it", id, q.ID)
	return true, s.ApproveOption(ctx, q, pick, g, g.ApprovedRev)
}

// Decides refuses, with ErrRefused, a retry of the draft of draft gate drafted while a question decides it: an open
// question pins it, or one is about to open, or the question that pins it was answered with another option.
func (s *Service) Decides(ctx context.Context, drafted gate.Gate) error {
	if s.d.Options == nil {
		return nil
	}
	q, answer, _, ok, err := s.d.Options.Pinning(ctx, drafted)
	switch {
	case err != nil || !ok:
		return err
	case q.ID != 0 && q.Status == gate.Answered && q.Answer == answer:
		return nil
	}
	return fmt.Errorf("%w: question gate %d decides draft gate %d: answer the question", ErrRefused, q.ID, drafted.ID)
}

// Pinned are the drafts an open message pins, by draft id, each with the id of the message that pins it. Such a
// draft waits on that message's question: close refuses approving its own gate until the message closes, settled
// after its answer, so the draft is no decision of its own until then.
func (s *Service) Pinned(ctx context.Context) (map[int64]int64, error) {
	if s.d.Options == nil {
		return nil, nil
	}
	return s.d.Options.PinnedDrafts(ctx)
}

// Unpinned are gs but the draft gates whose draft pinned (Service.Pinned) holds, in gs's order.
func Unpinned(gs []gate.Gate, pinned map[int64]int64) []gate.Gate {
	out := make([]gate.Gate, 0, len(gs))
	for _, g := range gs {
		if g.Kind == gate.KindDraft {
			if id, err := strconv.ParseInt(g.Subject, 10, 64); err == nil {
				if _, ok := pinned[id]; ok {
					continue
				}
			}
		}
		out = append(out, g)
	}
	return out
}

// Undelivered are the approved draft gates of the drafts failed names, whose delivery failed, by task: each waits on
// a person to retry or discard its draft, as an open draft gate waits to be sent. A draft's newest approved gate
// stands for it.
func Undelivered(ctx context.Context, where func(context.Context, Query) ([]gate.Gate, error), failed []int64) (map[task.ID][]gate.Gate, error) {
	out := map[task.ID][]gate.Gate{}
	if len(failed) == 0 {
		return out, nil
	}
	subjects := make([]string, len(failed))
	for i, id := range failed {
		subjects[i] = strconv.FormatInt(id, 10)
	}
	gs, err := where(ctx, Query{Kind: gate.KindDraft, Statuses: []gate.Status{gate.Approved}, Subjects: subjects})
	if err != nil {
		return nil, err
	}
	newest := map[string]gate.Gate{}
	for _, g := range gs {
		if cur, ok := newest[g.Subject]; !ok || g.ID > cur.ID {
			newest[g.Subject] = g
		}
	}
	for _, subject := range slices.Sorted(maps.Keys(newest)) {
		if g := newest[subject]; g.Task != "" {
			out[g.Task] = append(out[g.Task], g)
		}
	}
	return out, nil
}

// Supersede closes open gate id as superseded by by, its subject gone or
// replaced, with no consequence: the subject's owner settles the subject.
// It refuses an agent: no agent closes an open gate. A person supersedes
// a draft's gate only to replace it with its edit's.
func (s *Service) Supersede(ctx context.Context, id int64, by task.Actor) error {
	if by == task.ActorAgent || by == "" {
		return fmt.Errorf("%w: gate %d is superseded by its subject's owner, not by %s", ErrRefused, id, cmp.Or(string(by), "no one"))
	}
	g, err := s.d.Reader.Get(ctx, id)
	if err != nil {
		return err
	}
	if g.Status != gate.Open {
		return fmt.Errorf("%w: %d is %s", ErrResolved, id, g.Status)
	}
	closed, err := s.d.Store.Resolve(ctx, id, Resolution{Status: gate.Superseded, By: by})
	if err != nil || by == task.ActorPerson {
		return err
	}
	return s.endHeld(ctx, closed)
}

// Withdraw closes open step gate id as superseded by the workflow that opened it, whose subject is gone, and
// records gate.EventWithdrawn with reason on its task.
func (s *Service) Withdraw(ctx context.Context, id int64, reason string) error {
	g, err := s.d.Reader.Get(ctx, id)
	if err != nil {
		return err
	}
	if g.Kind != gate.KindStep {
		return fmt.Errorf("%w: gate %d is a %s gate; only a step gate is withdrawn", ErrRefused, id, g.Kind)
	}
	if err := s.Supersede(ctx, id, task.ActorWorkflow); err != nil {
		return err
	}
	if s.d.Events == nil {
		return nil
	}
	ev := resolvedEvent(g)
	ev.Kind, ev.Actor, ev.Session, ev.Data, ev.At = gate.EventWithdrawn, string(task.ActorWorkflow), "", reason, s.d.Clock.Now()
	return s.d.Events.RecordEvents(ctx, ev)
}

// ActingFor are the open gates that would act in task id's name: those of kind proposal, plan or step on its
// own unit, and the proposals on any task whose proposed verb names id in task.ArgTask.
func (s *Service) ActingFor(ctx context.Context, id task.ID) ([]gate.Gate, error) {
	own, err := s.d.Reader.Where(ctx, Query{Unit: task.UnitOf(id)})
	if err != nil {
		return nil, err
	}
	proposals, err := s.d.Reader.Where(ctx, Query{Kind: gate.KindProposal})
	if err != nil {
		return nil, err
	}
	var out []gate.Gate
	for _, g := range own {
		if g.Kind == gate.KindProposal || g.Kind == gate.KindPlan || g.Kind == gate.KindStep {
			out = append(out, g)
		}
	}
	for _, g := range proposals {
		if p, ok := coretasks.ProposedVerb(g); ok && p.Args[task.ArgTask] == string(id) &&
			!slices.ContainsFunc(out, func(o gate.Gate) bool { return o.ID == g.ID }) {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b gate.Gate) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// HoldsTask says whether an open gate of task id holds it open: one whose ClosesWith names one of its intents,
// a question to the person only the person, or the end of the task's unit, settles.
func (s *Service) HoldsTask(ctx context.Context, id task.ID) (bool, error) {
	gs, err := s.d.Reader.OfTask(ctx, id)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(gs, s.closesWithTask), nil
}

func (s *Service) closesWithTask(g gate.Gate) bool {
	def, err := s.def(g)
	return g.Status == gate.Open && err == nil && def.ClosesWith != "" && slices.Contains(g.Intents, def.ClosesWith)
}

// TaskEnded settles each gate of task id that HoldsTask counts and that opened by at, when by ended the task,
// through session when an agent did: the user's end, a person's or an agent's through a session the user drives,
// closes it with its ClosesWith intent, which refuses the gate, in their name, and supersedes one whose subject the
// session's own turn produced; a plugin's or a workflow's end, which only the end of the task's unit makes,
// supersedes it as moot. It never approves or answers, refuses any other agent, and logs what it returns.
func (s *Service) TaskEnded(ctx context.Context, id task.ID, by task.Actor, session string, at time.Time) (err error) {
	defer func() {
		if err != nil {
			s.logf("gates of ended task %s: %v", id, err)
		}
	}()
	user := by == task.ActorPerson
	switch by {
	case task.ActorAgent:
		if err := s.vouch(ctx, session); err != nil {
			return fmt.Errorf("%w: the gates of task %s close with it, not by %s", err, id, by)
		}
		user = true
	case "":
		return fmt.Errorf("%w: the gates of task %s close with it, not by no one", ErrRefused, id)
	}
	gs, err := s.d.Reader.OfTask(ctx, id)
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range gs {
		if !s.closesWithTask(g) || g.OpenedAt.After(at) {
			continue
		}
		switch {
		case user && g.Stamps(session):
			_, err = s.d.Store.Resolve(ctx, g.ID, Resolution{Status: gate.Superseded, By: by, Session: session})
		case user:
			def, _ := s.def(g)
			var r Resolution
			if r, err = withStatus(g, def, Resolution{Intent: def.ClosesWith, By: by, Session: session}); err == nil {
				_, err = s.close(ctx, g, r)
			}
		default:
			err = s.Supersede(ctx, g.ID, by)
		}
		if err != nil && !errors.Is(err, ErrResolved) {
			errs = append(errs, fmt.Errorf("gate %d: %w", g.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Tick resolves every open gate whose Deadline is not after now to its
// Default, with the rule window, but a draft gate a question pins, which it
// leaves to the question, then runs the consequence of each resolved
// gate whose consequence never ran, as when the daemon stopped between the
// gate's resolution and its consequence.
func (s *Service) Tick(ctx context.Context, now time.Time) error {
	due, err := s.d.Store.Due(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range due {
		if _, err := s.resolve(ctx, g.ID, Resolution{Rule: RuleWindow}, now); err != nil && !errors.Is(err, errForQuestion) {
			errs = append(errs, fmt.Errorf("gate %d: %w", g.ID, err))
		}
	}
	return errors.Join(append(errs, s.noteCut(ctx), s.replay(ctx))...)
}

// replay runs the consequence of every resolved gate whose consequence never
// ran and does not run now. A consequence that fails is logged: what ran of
// it before the daemon stopped may have settled its subject already.
func (s *Service) replay(ctx context.Context) error {
	unapplied, err := s.d.Store.Unapplied(ctx)
	if err != nil {
		return err
	}
	for _, g := range unapplied {
		if !s.claim(g.ID) {
			continue
		}
		s.logf("gate %d resolved %s: running its consequence, which had not run", g.ID, g.Status)
		if err := s.applied(ctx, g); err != nil {
			s.logf("%v", err)
		}
		s.release(g.ID)
	}
	return nil
}

// NextDeadline is the earliest Deadline of an open gate, zero when none
// has one.
func (s *Service) NextDeadline(ctx context.Context) (time.Time, error) {
	open, err := s.d.Reader.Where(ctx, Query{})
	if err != nil {
		return time.Time{}, err
	}
	var next time.Time
	for _, g := range open {
		if !g.Deadline.IsZero() && (next.IsZero() || g.Deadline.Before(next)) {
			next = g.Deadline
		}
	}
	return next, nil
}

func (s *Service) resolve(ctx context.Context, id int64, r Resolution, now time.Time) (gate.Gate, error) {
	g, err := s.d.Reader.Get(ctx, id)
	if err != nil {
		return gate.Gate{}, err
	}
	if g.Status != gate.Open {
		return g, fmt.Errorf("%w: %d is %s", ErrResolved, id, g.Status)
	}
	def, err := s.def(g)
	if err != nil {
		return gate.Gate{}, err
	}
	switch {
	case r.By == task.ActorPerson && r.Rule == "":
		r.Session = ""
	case r.By == task.ActorAgent && r.Rule == "":
		if err := s.vouch(ctx, r.Session); err != nil {
			return gate.Gate{}, err
		}
	case r.Rule == RuleWindow && (r.By == "" || r.By == task.ActorWorkflow):
		if g.Deadline.IsZero() || now.Before(g.Deadline) || g.Default == "" || r.Intent != "" && r.Intent != g.Default {
			return gate.Gate{}, fmt.Errorf("%w: gate %d has no window passed to its default", ErrRefused, id)
		}
		r.Intent, r.By = g.Default, task.ActorWorkflow
	case r.By == task.ActorWorkflow && r.Rule != "":
		held, ok := s.released(g, def, s.decide(ctx, g, s.d.Policy))
		if !ok || held.Rule != r.Rule || r.Intent != "" && r.Intent != held.Intent {
			return gate.Gate{}, fmt.Errorf("%w: the policy does not release gate %d by rule %q", ErrRefused, id, r.Rule)
		}
		r = held
	default:
		return gate.Gate{}, fmt.Errorf("%w: gate %d is resolved by a person or a trusted rule, not by %s", ErrRefused, id, cmp.Or(string(r.By), "no one"))
	}
	if r, err = withStatus(g, def, r); err != nil {
		return gate.Gate{}, err
	}
	return s.close(ctx, g, r)
}

// vouch refuses, with ErrRefused, an agent acting through session unless the user drives the session, which may
// have produced the gate's subject itself: the user, prompting it, decides.
func (s *Service) vouch(ctx context.Context, session string) error {
	if session == "" || s.d.Sessions == nil {
		return fmt.Errorf("%w: an agent resolves a gate only through a session the user drives", ErrRefused)
	}
	driven, err := s.d.Sessions.UserDriven(ctx, session)
	switch {
	case err != nil:
		return err
	case !driven:
		return fmt.Errorf("%w: the user does not drive session %s: the loop typed into it last, and the user has not prompted it since", ErrRefused, session)
	}
	return nil
}

// released is the resolution dec gives g when it resolves it at once.
func (s *Service) released(g gate.Gate, def Def, dec Decision) (Resolution, bool) {
	want := gate.Approved
	switch {
	case dec.Mode.Releases():
	case dec.Mode == gate.ModeDryRun && g.Kind == gate.KindDraft:
		want = gate.Rejected
	default:
		return Resolution{}, false
	}
	in, ok := statusIntent(g, def, want)
	if !ok {
		s.logf("gate %s of kind %s held: %s releases it, but it has no %s intent", def.Name, g.Kind, dec.Mode, want)
		return Resolution{}, false
	}
	return Resolution{Status: want, Intent: in.Name, By: task.ActorWorkflow, Rule: cmp.Or(dec.Rule, string(dec.Mode))}, true
}

// errForQuestion marks an approval of a draft gate refused because a question pins the draft.
var errForQuestion = errors.New("its question decides it")

// close resolves g with r and applies its consequence. It is the one path every resolution takes, so it refuses
// there any approval of a draft gate whose draft a question pins but the answer that picks it: a person's or a
// session's (Resolve turns those into the pick first), a rule's at the gate's open or later, a window's.
func (s *Service) close(ctx context.Context, g gate.Gate, r Resolution) (gate.Gate, error) {
	if g.Kind == gate.KindDraft && r.Status == gate.Approved && !r.pick && s.d.Options != nil {
		q, _, _, pinned, err := s.d.Options.Pinning(ctx, g)
		if err != nil {
			return gate.Gate{}, err
		}
		if pinned {
			return gate.Gate{}, fmt.Errorf("%w: %w: question gate %d pins the draft of gate %d", ErrRefused, errForQuestion, q.ID, g.ID)
		}
	}
	if !s.claim(g.ID) {
		return gate.Gate{}, fmt.Errorf("%w: %d resolves now", ErrResolved, g.ID)
	}
	defer s.release(g.ID)
	closed, err := s.d.Store.Resolve(ctx, g.ID, r)
	if err != nil {
		return closed, err
	}
	return closed, errors.Join(s.applied(ctx, closed), s.endHeld(ctx, closed))
}

// SettleHeld ends task id when Tasks opened it only to hold gates and none of them is open, in the category the
// last gate to close that names one ends it in; it settles a task whose gates closed before endHeld ran.
func (s *Service) SettleHeld(ctx context.Context, id task.ID) error {
	gs, err := s.d.Reader.OfTask(ctx, id)
	if err != nil {
		return err
	}
	var last gate.Gate
	for _, g := range gs {
		if _, ends := s.endsTask(g); ends && g.Status != gate.Open && !g.ClosedAt.Before(last.ClosedAt) {
			last = g
		}
	}
	if last.ID == 0 {
		return nil
	}
	return s.endHeld(ctx, last)
}

// SettleEnded settles every task a closed gate whose status ends a held task was on, as SettleHeld does, so a task
// left open by gates that closed before their declaration ended it ends now.
func (s *Service) SettleEnded(ctx context.Context) error {
	closed, err := s.d.Reader.Where(ctx, Query{Statuses: []gate.Status{gate.Approved, gate.Rejected, gate.Answered, gate.Dismissed, gate.Superseded}})
	if err != nil {
		return err
	}
	seen := map[task.ID]bool{}
	var errs []error
	for _, g := range closed {
		if _, ends := s.endsTask(g); !ends || g.Task == "" || seen[g.Task] {
			continue
		}
		seen[g.Task] = true
		errs = append(errs, s.SettleHeld(ctx, g.Task))
	}
	return errors.Join(errs...)
}

// endHeld ends the task closed gate g was on when Tasks opened it only to hold gates and none of them is open now,
// in the category g's EndsTask names for its status.
func (s *Service) endHeld(ctx context.Context, g gate.Gate) error {
	held, ok := s.d.Tasks.(HeldTasks)
	if !ok || g.Task == "" {
		return nil
	}
	c, ends := s.endsTask(g)
	if !ends {
		return nil
	}
	gs, err := s.d.Reader.OfTask(ctx, g.Task)
	if err != nil || slices.ContainsFunc(gs, func(o gate.Gate) bool { return o.Status == gate.Open }) {
		return err
	}
	return held.EndHeld(ctx, g.Task, c)
}

// endsTask is the category closed gate g ends a task held only for gates in, as its gate's EndsTask names it.
func (s *Service) endsTask(g gate.Gate) (task.Category, bool) {
	def, err := s.def(g)
	if err != nil {
		return "", false
	}
	c, ok := def.EndsTask[g.Status]
	return c, ok
}

// applied runs g's consequence and marks it run, failed or not: a failure is
// a person's to retry. A consequence its context cut stays unmarked, for the
// tick to run again, but one its port runs Once, marked before it runs.
func (s *Service) applied(ctx context.Context, g gate.Gate) error {
	if o, ok := s.port(g.Kind).(Once); ok && o.Once(g) {
		return s.once(ctx, g)
	}
	err := s.apply(ctx, g)
	if ctx.Err() != nil {
		return err
	}
	if merr := s.d.Store.Applied(ctx, g.ID); merr != nil {
		err = errors.Join(err, fmt.Errorf("marking gate %d's consequence run: %w", g.ID, merr))
	}
	return err
}

// once marks g's consequence run, then runs it: begun until it ends when
// the store keeps that, so a stop that cuts it leaves it to report.
func (s *Service) once(ctx context.Context, g gate.Gate) error {
	b, begun := s.d.Store.(Begun)
	mark := s.d.Store.Applied
	if begun {
		mark = b.Begin
	}
	if err := mark(ctx, g.ID); err != nil {
		return fmt.Errorf("marking gate %d's consequence run: %w", g.ID, err)
	}
	err := s.apply(ctx, g)
	if !begun || ctx.Err() != nil {
		return err
	}
	if eerr := b.End(ctx, g.ID); eerr != nil {
		err = errors.Join(err, fmt.Errorf("marking gate %d's consequence ended: %w", g.ID, eerr))
	}
	return err
}

// noteCut keeps, for Cut, each gate whose at-most-once consequence began,
// never ended and does not run now, and ends it, so it is reported once.
func (s *Service) noteCut(ctx context.Context) error {
	b, ok := s.d.Store.(Begun)
	if !ok {
		return nil
	}
	begun, err := b.Begun(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, g := range begun {
		if !s.claim(g.ID) {
			continue
		}
		s.logf("gate %d resolved %s on %s: the daemon stopped while its consequence ran, which may not have run", g.ID, g.Status, g.Unit)
		s.mu.Lock()
		s.cut[g.ID] = g
		s.mu.Unlock()
		errs = append(errs, b.End(ctx, g.ID))
		s.release(g.ID)
	}
	return errors.Join(errs...)
}

// decide is p's decision on g; with no policy, or one that fails, g waits.
func (s *Service) decide(ctx context.Context, g gate.Gate, p Policy) Decision {
	if p == nil {
		return Decision{Mode: gate.ModeWait}
	}
	dec, err := p.Decide(ctx, g)
	switch {
	case err != nil:
		s.logf("gate %s of kind %s on %s waits: its approval failed: %v", g.Name, g.Kind, g.Unit, err)
		return Decision{Mode: gate.ModeWait}
	case !dec.Mode.AppliesTo(g.Kind):
		s.logf("gate %s of kind %s on %s waits: %s applies to a draft gate only", g.Name, g.Kind, g.Unit, dec.Mode)
		return Decision{Mode: gate.ModeWait}
	case dec.Mode == gate.ModeDelay && dec.Window <= 0:
		s.logf("gate %s of kind %s on %s waits: a delay with no window", g.Name, g.Kind, g.Unit)
		return Decision{Mode: gate.ModeWait}
	}
	return dec
}

// port is the consequence port of gates of kind k, nil when none is wired.
func (s *Service) port(k gate.Kind) any {
	var p any
	switch k {
	case gate.KindDraft:
		p = s.d.Publisher
	case gate.KindPlan:
		p = s.d.Releaser
	case gate.KindQuestion, gate.KindPost:
		p = s.d.Deliverer
	case gate.KindProposal:
		p = s.d.Decider
	case gate.KindTrust:
		p = s.d.Unblocker
	}
	return p
}

// apply runs the consequence g's kind names.
func (s *Service) apply(ctx context.Context, g gate.Gate) error {
	var err error
	switch g.Kind {
	case gate.KindDraft:
		if s.d.Publisher != nil {
			err = s.d.Publisher.Publish(ctx, g)
		}
	case gate.KindPlan:
		if s.d.Releaser != nil {
			err = s.d.Releaser.Release(ctx, g)
		}
	case gate.KindQuestion, gate.KindPost:
		if s.d.Deliverer != nil {
			err = s.d.Deliverer.Deliver(ctx, g)
		}
	case gate.KindProposal:
		if s.d.Decider != nil {
			err = s.d.Decider.Decide(ctx, g)
		}
	case gate.KindTrust:
		if s.d.Unblocker != nil {
			err = s.d.Unblocker.Unblock(ctx, g)
		}
	case gate.KindStep:
		if s.d.Events != nil {
			err = s.d.Events.RecordEvents(ctx, resolvedEvent(g))
		}
	}
	if err != nil {
		return fmt.Errorf("gate %d resolved %s, its consequence failed: %w", g.ID, g.Status, err)
	}
	return nil
}

// def is g's declaration: by its name, else the first gate of its kind.
func (s *Service) def(g gate.Gate) (Def, error) {
	var def Def
	ok := false
	if s.d.Profile != nil {
		if g.Name != "" {
			def, ok = s.d.Profile.Gate(g.Name)
		} else {
			def, ok = s.d.Profile.FirstOf(g.Kind)
		}
	}
	switch {
	case !ok:
		return Def{}, fmt.Errorf("%w: %s", ErrNoDef, cmp.Or(g.Name, "of kind "+string(g.Kind)))
	case g.Kind != "" && def.Kind != g.Kind:
		return Def{}, fmt.Errorf("%w: gate %s is of kind %s, not %s", ErrNoDef, def.Name, def.Kind, g.Kind)
	}
	return def, nil
}

// withStatus is r with the status gates.toml gives its intent, which g
// must offer; an answer only for an intent that takes text, and one it
// needs.
func withStatus(g gate.Gate, def Def, r Resolution) (Resolution, error) {
	i := slices.IndexFunc(def.Intents, func(in Intent) bool { return in.Name == r.Intent })
	if i < 0 || !slices.Contains(g.Intents, r.Intent) {
		return Resolution{}, fmt.Errorf("%w: gate %d has no intent %q", ErrIntent, g.ID, r.Intent)
	}
	in := def.Intents[i]
	switch {
	case in.Answer && r.Answer == "":
		return Resolution{}, fmt.Errorf("%w: %s needs an answer", ErrIntent, in.Name)
	case !in.Answer && r.Answer != "":
		return Resolution{}, fmt.Errorf("%w: %s takes no answer", ErrIntent, in.Name)
	}
	r.Status = in.Status
	return r, nil
}

// statusIntent is the first intent g offers that gates.toml resolves to want.
func statusIntent(g gate.Gate, def Def, want gate.Status) (Intent, bool) {
	for _, name := range g.Intents {
		i := slices.IndexFunc(def.Intents, func(in Intent) bool { return in.Name == name })
		if i >= 0 && def.Intents[i].Status == want && !def.Intents[i].Answer {
			return def.Intents[i], true
		}
	}
	return Intent{}, false
}

// taskOf is the task holding u: u's own when it is a task, else the first
// open task that holds it, else the unit's own task (OwnTasks), reopened
// when done, else a new capture task named title: a gate on a done task would
// wait where no list shows it.
func (s *Service) taskOf(ctx context.Context, u unit.Unit, title string) (task.ID, error) {
	if id, ok := task.IDOf(u); ok {
		return id, nil
	}
	if s.d.Tasks == nil {
		return "", nil
	}
	r := coretasks.OpenRequest{Title: title, Origin: task.OriginGate}
	if !u.IsZero() {
		ts, err := s.d.Tasks.TasksOf(ctx, u)
		if err != nil {
			return "", err
		}
		if i := slices.IndexFunc(ts, func(t task.Task) bool { return t.Category != task.CategoryDone && t.Category != task.CategoryDropped }); i >= 0 {
			return ts[i].ID, nil
		}
		if own, ok := s.d.Tasks.(OwnTasks); ok {
			id, found, err := own.ReopenOwn(ctx, u)
			if err != nil || found {
				return id, err
			}
		}
		r.Unit = &u
	}
	t, err := s.d.Tasks.Open(ctx, r)
	return t.ID, err
}

// resolvedEvent is the event resolved step gate g records: on its task, or
// its unit when it has none.
func resolvedEvent(g gate.Gate) port.Event {
	u := g.Unit
	if g.Task != "" {
		u = task.UnitOf(g.Task)
	}
	return port.Event{Unit: u, Kind: gate.EventResolved, Key: fmt.Sprintf("%s/%d", g.Name, g.ID), Actor: string(g.By), Session: g.BySession, Data: g.Intent, At: g.ClosedAt}
}

// claimQuestion claims question gate id for the decision of one of its options; false when another decision
// holds it. release ends the claim.
func (s *Service) claimQuestion(id int64) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deciding[id] {
		return nil, false
	}
	s.deciding[id] = true
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.deciding, id)
	}, true
}

func (s *Service) isDeciding(id int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deciding[id]
}
