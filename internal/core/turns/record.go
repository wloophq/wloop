package turns

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wloophq/wloop/internal/domain/gate"
	dintent "github.com/wloophq/wloop/internal/domain/intent"
	"github.com/wloophq/wloop/internal/domain/task"

	coreitems "github.com/wloophq/wloop/internal/core/items"
	"github.com/wloophq/wloop/internal/core/port"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/record"
	"github.com/wloophq/wloop/internal/domain/turn"
	"github.com/wloophq/wloop/internal/domain/unit"
)

type RecordRequest struct {
	Session, AgentSession, Turn string
	// Unit is set when the command line names it; MCP does not.
	Unit unit.Unit
	// Via is "mcp" or "socket", written into turn_ended's data.
	Via    string
	Record record.Record
}

// KindLateRecord is the event of a record stored for the history of a
// replaced or dismissed turn, whose state it leaves alone.
const KindLateRecord = "late_record" // Key = turn id:hash[:12]

type Recorded struct {
	Unit  unit.Unit
	State record.State
	Added bool
	// Note tells the agent its record changes nothing: the turn was replaced
	// or dismissed.
	Note string
	// Ledger is what the items ledger made of the record's ops; nil when
	// none were applied.
	Ledger *coreitems.Result
	// Dropped counts the record's ops left unapplied because the turn had
	// already ended or was replaced.
	Dropped int

	// result is the unit the record produced for the turn's task; zero
	// when it attaches none.
	result unit.Unit
}

// DroppedNote tells the agent its ops did not reach the ledger; "" when
// none were dropped.
func (r Recorded) DroppedNote() string {
	if r.Dropped == 0 {
		return ""
	}
	return "Ledger: not applied; this turn already ended (or was replaced). List them in your next turn's record."
}

// RecordTurnEnd stores the record an agent ended its turn with. It returns
// record.Problems for a malformed record and a Refusal when the turn is not
// the caller's.
func (s *Service) RecordTurnEnd(ctx context.Context, r RecordRequest) (Recorded, error) {
	return s.recordEnd(ctx, r, false)
}

// recordEnd stores a record; only EndHeadless records a headless turn, and it records nothing else.
func (s *Service) recordEnd(ctx context.Context, r RecordRequest, byHeadless bool) (Recorded, error) {
	s.mu.Lock()
	got, evs, ops, err := s.recordTurnEnd(ctx, r, byHeadless)
	s.mu.Unlock()
	if err != nil {
		return got, err
	}
	defer s.openMissing(ctx)
	if len(ops) > 0 {
		got.Ledger = s.applyLedger(context.WithoutCancel(ctx), ops)
	}
	if len(evs) > 0 {
		s.publish(evs...)
		s.changed(ctx, got.Unit)
	}
	if !got.result.IsZero() {
		s.attachResult(context.WithoutCancel(ctx), got.Unit, got.result)
	}
	if o := r.Record.Outcome; got.Added && got.Note == "" && r.Record.State == record.Done && o != nil && o.Draft != nil && o.URL == "" {
		if err := s.DraftRecorded(context.WithoutCancel(ctx), got.Unit, r.Turn, *o.Draft); err != nil {
			s.logf("filling the url of turn %s from its sent draft %d: %v", r.Turn, o.Draft.ID, err)
		}
	}
	return got, nil
}

// attachResult attaches u to the task of the turn's unit on; a failure is
// logged, since the record is stored.
func (s *Service) attachResult(ctx context.Context, on, u unit.Unit) {
	id, _ := task.IDOf(on)
	if err := s.Results.Attach(ctx, id, u); err != nil {
		s.logf("turn result %s on %s: %v", u, on, err)
	}
}

// resultOf is the unit rec's outcome url names when rules attach it to the
// task the turn on u serves; zero otherwise.
func (s *Service) resultOf(u unit.Unit, rules dintent.RecordRules, rec record.Record) unit.Unit {
	if s.Results == nil || !rules.AttachURL || rec.State != record.Done || rec.Outcome == nil || rec.Outcome.URL == "" {
		return unit.Unit{}
	}
	if _, ok := task.IDOf(u); !ok {
		return unit.Unit{}
	}
	got, _ := s.Results.UnitOf(rec.Outcome.URL)
	return got
}

// applyLedger applies a stored record's ops. A whole-call failure refuses
// each op with its reason; one the agent can retry says so, since the same
// record applies its ops again and an applied op re-applies as a no-op.
func (s *Service) applyLedger(ctx context.Context, ops []items.Op) *coreitems.Result {
	res, err := s.Items.Apply(ctx, items.Turn, ops)
	if err == nil {
		return &res
	}
	s.logf("turn ledger: %v", err)
	reason := fmt.Sprintf("may not have applied (%v); calling turn_end again with the same record is safe", err)
	if disabled := (*coreitems.DisabledError)(nil); errors.As(err, &disabled) {
		reason = disabled.Error()
	}
	res = coreitems.Result{Applied: []coreitems.Applied{}, Proposed: []coreitems.Proposal{}, Refused: make([]coreitems.Refused, 0, len(ops))}
	for i, o := range ops {
		res.Refused = append(res.Refused, coreitems.Refused{Index: i, Op: o, Reason: reason})
	}
	return &res
}

// ledgerOps are the ops of the turn's last record when it is the record
// that ended the turn: no earlier record of the turn closed it.
func (s *Service) ledgerOps(b *turn.Book, seq int64) []items.Op {
	if s.Items == nil {
		return nil
	}
	var recs []turn.Record
	for _, r := range b.Records {
		if r.TurnSeq == seq {
			recs = append(recs, r)
		}
	}
	if len(recs) == 0 {
		return nil
	}
	for _, r := range recs[:len(recs)-1] {
		if r.Record.State.ClosesTurn() {
			return nil
		}
	}
	return turn.LedgerOps(b.Unit, recs[len(recs)-1])
}

func (s *Service) recordTurnEnd(ctx context.Context, r RecordRequest, byHeadless bool) (Recorded, []port.Event, []items.Op, error) {
	b, ok, err := s.Store.BookOf(ctx, Key{Turn: r.Turn})
	if err != nil {
		return Recorded{}, nil, nil, err
	}
	t, found := b.ByID(r.Turn)
	if !ok || !found || r.Turn == "" {
		return Recorded{}, nil, nil, Refusal{fmt.Sprintf("no turn %q; record the turn your instructions name", r.Turn)}
	}
	if headless(*t) != byHeadless {
		if byHeadless {
			return Recorded{}, nil, nil, Refusal{fmt.Sprintf("turn %s is not headless", r.Turn)}
		}
		return Recorded{}, nil, nil, Refusal{fmt.Sprintf("turn %s is headless; its call records it", r.Turn)}
	}
	if !owns(t, r.Session) {
		return Recorded{}, nil, nil, Refusal{"this turn belongs to another session; record only the turn your instructions name"}
	}
	note := lateNote(&b, t)
	if note == "" {
		if err := s.newestOf(ctx, r.Session, b.Unit, t.Seq); err != nil {
			return Recorded{}, nil, nil, err
		}
	}
	if !r.Unit.IsZero() && r.Unit != b.Unit {
		return Recorded{}, nil, nil, Refusal{fmt.Sprintf("turn %s is on %s, not %s", r.Turn, b.Unit.Label(), r.Unit.Label())}
	}
	if s.Intents == nil {
		return Recorded{}, nil, nil, ErrNoIntents
	}
	rules, err := s.Intents.Rules(string(t.Intent))
	if err != nil {
		return Recorded{}, nil, nil, Refusal{fmt.Sprintf("%v; the turn's record cannot be checked", err)}
	}
	if err := r.Record.Validate(rules); err != nil {
		return Recorded{}, nil, nil, err
	}
	if note == "" {
		if err := s.decidedPins(ctx, r.Record.Question); err != nil {
			return Recorded{}, nil, nil, err
		}
	}
	if err := opsOnUnit(r.Record, b.Unit); err != nil {
		return Recorded{}, nil, nil, err
	}
	hash := b.RecordHash(t.Seq, r.Record)
	added := b.Record(turn.Record{
		TurnSeq: t.Seq, Session: r.Session, AgentSession: r.AgentSession, Head: t.Head, Hash: hash,
		At: s.now(), Record: r.Record,
	})
	out := Recorded{Unit: b.Unit, State: r.Record.State, Added: added, Note: note}
	if s.Items != nil {
		out.Dropped = len(r.Record.Ledger)
	}
	if note != "" {
		if !added {
			return out, nil, nil, nil
		}
		late := s.event(b.Unit, KindLateRecord, r.Turn+":"+short(hash), r.Record.EventData())
		_, err := s.Store.Save(ctx, b, late)
		return out, nil, nil, err
	}
	ops := s.ledgerOps(&b, t.Seq)
	if len(ops) > 0 {
		out.Dropped = 0
	}
	if !added {
		return out, nil, ops, nil
	}
	out.result = s.resultOf(b.Unit, rules, r.Record)
	data := r.Record.EventData()
	if r.Via != "" {
		data += " (via " + r.Via + ")"
	}
	ev := s.event(b.Unit, KindTurnEnded, r.Turn+":"+short(hash), data)
	if _, err := s.Store.Save(ctx, b, ev); err != nil {
		return Recorded{}, nil, nil, err
	}
	s.ended(b.Unit, *t, r.Record)
	return out, []port.Event{ev}, ops, nil
}

// opsOnUnit refuses a record whose op names a unit other than the turn's;
// an anchor and a link's target may still name another unit.
func opsOnUnit(rec record.Record, u unit.Unit) error {
	var p record.Problems
	for i, o := range rec.Ledger {
		if !o.Unit.IsZero() && o.Unit != u {
			p = append(p, fmt.Sprintf("ledger[%d] unit: ops act on this turn's unit (%s); leave unit out", i, u.Label()))
		}
	}
	if len(p) == 0 {
		return nil
	}
	return p
}

func lateNote(b *turn.Book, t *turn.Turn) string {
	switch t.State {
	case turn.Dismissed:
		return "this turn was dismissed; your record changes nothing"
	case turn.Replaced:
		if by, ok := bySeq(b, t.ReplacedBy); ok {
			return fmt.Sprintf("this turn was replaced by turn %s; your record changes nothing", by.ID)
		}
		return "this turn was replaced; your record changes nothing"
	}
	return ""
}

// owns says whether the caller may record t: its session, the session it was
// sent to, or any caller without a handle for a turn by hand started outside
// Orca.
func owns(t *turn.Turn, handle string) bool {
	if handle == "" {
		return t.Session == "" && t.SentTo == ""
	}
	return t.Session == handle || t.SentTo == handle
}

func (s *Service) newestOf(ctx context.Context, handle string, ref unit.Unit, seq int64) error {
	if handle == "" {
		return nil
	}
	hb, ok, err := s.Store.BookOf(ctx, Key{Session: handle})
	if err != nil || !ok {
		return err
	}
	if newest, ok := sessionTurn(&hb, handle); ok && (hb.Unit != ref || newest.Seq != seq) {
		return Refusal{fmt.Sprintf("this session's turn is now %s; record that one", newest.ID)}
	}
	return nil
}

// SessionStart is what the SessionStart hook reports; Agent is the hook's
// agent.
type SessionStart struct {
	Session, Pane, WorkspaceID, AgentSession, Source, Cwd, Home string
	Agent, Transcript                                           string
}

// SessionStarted upserts the session the SessionStart hook reports, filling
// empty fields and never clearing one. The pane follows the process that
// started last.
func (s *Service) SessionStarted(ctx context.Context, st SessionStart) error {
	if st.Session == "" {
		return errors.New("a session start needs a handle")
	}
	var saved turn.Session
	err := s.saveSession(ctx, st.Session, func(cur *turn.Session, now time.Time) (string, string) {
		for _, f := range []struct {
			dst *string
			src string
		}{{&cur.WorkspaceID, st.WorkspaceID}, {&cur.Worktree, st.Cwd}, {&cur.Home, st.Home}} {
			if *f.dst == "" {
				*f.dst = f.src
			}
		}
		cur.Pane = cmp.Or(st.Pane, cur.Pane)
		if st.AgentSession != "" {
			cur.AgentSession = st.AgentSession
		}
		if st.Source == "startup" || st.Source == "resume" {
			cur.StartedAt = now
		}
		saved = *cur
		return KindSessionStarted, st.Session + ":" + now.Format(time.RFC3339Nano)
	})
	if err != nil {
		return err
	}
	s.saveAgentSession(ctx, AgentSessionInfo{ID: st.AgentSession, Kind: st.Agent, Session: st.Session,
		Home: saved.Home, Worktree: saved.Worktree, Transcript: st.Transcript})
	return nil
}

// MCPSeen notes an MCP initialize from the process the handle addresses; it
// may arrive before the SessionStart hook, and before the loop bound the
// handle of a session it started, which then takes it when bound. The lookup
// and the note share mu with every bind, so a bind cannot slip between them.
func (s *Service) MCPSeen(ctx context.Context, handle string) error {
	if handle == "" {
		return errors.New("an MCP sighting needs a handle")
	}
	s.mu.Lock()
	id, ok, err := s.SessionOfHandle(ctx, handle)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if !ok {
		s.noteUnboundMCP(handle, s.now())
		s.mu.Unlock()
		return nil
	}
	ev, err := s.applySession(ctx, id, func(cur *turn.Session, now time.Time) (string, string) {
		cur.MCPAt = now
		return KindMCPSeen, id + ":" + now.Format(time.RFC3339Nano)
	})
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.publish(ev)
	return nil
}

func (s *Service) saveSession(ctx context.Context, handle string, apply func(cur *turn.Session, now time.Time) (kind, key string)) error {
	s.mu.Lock()
	ev, err := s.applySession(ctx, handle, apply)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.publish(ev)
	return nil
}

func (s *Service) applySession(ctx context.Context, handle string, apply func(cur *turn.Session, now time.Time) (kind, key string)) (port.Event, error) {
	cur, ok, err := s.Registry.Session(ctx, handle)
	if err != nil {
		return port.Event{}, err
	}
	if !ok {
		cur = turn.Session{ID: handle}
	}
	now := s.now()
	kind, key := apply(&cur, now)
	ev := s.event(unit.Unit{}, kind, key, "")
	return ev, s.Registry.SaveSession(ctx, cur, ev)
}

// endedTurn is turn t on u, which ended.
type endedTurn struct {
	u unit.Unit
	t turn.Turn
}

// ended notes, under s.mu, that turn t on u ended with rec, so that
// openMissing opens its intent's missing gate when rec is no record or a
// failed one.
func (s *Service) ended(u unit.Unit, t turn.Turn, rec record.Record) {
	if rec.State == record.UnrecordedState || rec.State == record.Failed {
		s.unrecorded = append(s.unrecorded, endedTurn{u, t})
	}
}

// missingPrefix keeps a missing gate's Subject from reading as a message id.
const missingPrefix = "turn/"

// MissingSubject is the Subject of the gate turn id opens when it ends
// without its record or failed.
func MissingSubject(id string) string { return missingPrefix + id }

// MissingTurn is the turn id a missing gate's Subject names; false for any
// other subject.
func MissingTurn(subject string) (string, bool) {
	id, ok := strings.CutPrefix(subject, missingPrefix)
	return id, ok && id != ""
}

// openMissing opens, outside s.mu, the gate record.missing names for each
// turn that ended without a record or failed; a turn of an intent that
// names no missing gate opens nothing.
func (s *Service) openMissing(ctx context.Context) {
	s.mu.Lock()
	ended := s.unrecorded
	s.unrecorded = nil
	s.mu.Unlock()
	if s.Gates == nil || s.Intents == nil {
		return
	}
	for _, e := range ended {
		rules, err := s.Intents.Rules(string(e.t.Intent))
		if err != nil || rules.Missing == "" {
			continue
		}
		g := gate.Gate{Unit: e.u, Name: rules.Missing, Subject: MissingSubject(e.t.ID), Session: e.t.Session}
		if id, ok := task.IDOf(e.u); ok {
			g.Task = id
		}
		if _, err := s.Gates.OpenNamed(context.WithoutCancel(ctx), rules.Missing, g); err != nil {
			s.logf("turn %s on %s ended without its record: %v", e.t.ID, e.u, err)
		}
	}
}
