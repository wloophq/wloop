package factsession

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wloophq/wloop/internal/core/port"
	"github.com/wloophq/wloop/internal/core/turns"
	"github.com/wloophq/wloop/internal/domain/turn"
	"github.com/wloophq/wloop/internal/domain/unit"
	"github.com/wloophq/wloop/internal/domain/workflow"
	wsdomain "github.com/wloophq/wloop/internal/domain/workspace"
)

// quietStates are the newest turn states cleanup.idle applies to.
var quietStates = []turn.State{turn.Done, turn.Settled, turn.Failed}

// world is one read of the registry, the managers' snapshot and the turn
// books, shared by the facts of every session in it.
type world struct {
	p    *Provider
	key  worldKey
	snap *wsdomain.Snapshot
	// open are the registry's sessions not closed, by id; terminals the
	// processes of the snapshot that a session took, by session id.
	open      map[string]turn.Session
	terminals map[string]wsdomain.Terminal
	spaces    map[string]wsdomain.Workspace
	agents    []turns.AgentObservation
	units     map[string]unit.Unit
	books     map[unit.Unit]turn.Book
	// states are the units' states as their sources reported them, and
	// repo the repository of a unit.
	states map[unit.Unit]string
	repo   func(unit.Unit) string
	// transcripts are each session's known transcript file.
	transcripts map[string]string
	// closedByManager are the dormant sessions their manager's record closed.
	closedByManager map[string]bool
}

type worldKey struct {
	snapshot uint64
	log      port.Generation
}

// read is the world as of the snapshot's and the change log's generations,
// read again when either moved.
func (p *Provider) read(ctx context.Context) (*world, error) {
	snap, err := p.d.Snapshot.Read(ctx, wsdomain.PartWorkspaces|wsdomain.PartPanes|wsdomain.PartTerminals)
	if err != nil {
		return nil, err
	}
	key := worldKey{snapshot: snap.Gen}
	if p.d.Changes != nil {
		key.log = p.d.Changes.Gen()
		p.mu.Lock()
		cached := p.cached
		p.mu.Unlock()
		if cached != nil && cached.key == key {
			return cached, nil
		}
	}
	w, err := p.build(ctx, snap)
	if err != nil {
		return nil, err
	}
	w.key = key
	p.mu.Lock()
	p.cached = w
	p.mu.Unlock()
	return w, nil
}

func (p *Provider) build(ctx context.Context, snap *wsdomain.Snapshot) (*world, error) {
	svc := p.d.Turns
	w := &world{p: p, snap: snap, open: map[string]turn.Session{}, terminals: map[string]wsdomain.Terminal{}, spaces: map[string]wsdomain.Workspace{}}
	sessions, err := svc.Registry.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	w.transcripts, w.closedByManager = map[string]string{}, map[string]bool{}
	for _, s := range sessions {
		w.open[s.ID] = s
		if p.d.ClosedByManager != nil && s.State() == turn.SessionDormant && s.Manager != "" {
			closed, err := p.d.ClosedByManager(ctx, s.Manager, s.ID, s.LastHandle)
			if err != nil {
				return nil, err
			}
			w.closedByManager[s.ID] = closed
		}
		if p.d.Transcript != nil && s.AgentSession != "" {
			path, err := p.d.Transcript(ctx, s.AgentSession)
			if err != nil {
				return nil, err
			}
			w.transcripts[s.ID] = path
		}
	}
	for _, ws := range snap.Workspaces {
		w.spaces[ws.ID] = ws
	}
	for _, t := range snap.Processes() {
		id, known, err := svc.Registry.(turns.Handles).SessionOf(ctx, t.Manager, t.Handle)
		if err != nil {
			return nil, err
		}
		if known {
			w.terminals[id] = t
		}
	}
	if w.agents, err = svc.Sessions.Agents(ctx); err != nil {
		return nil, err
	}
	if w.units, err = svc.Store.UnitsOf(ctx, w.ids()); err != nil {
		return nil, err
	}
	var wanted []unit.Unit
	for _, u := range w.units {
		if !slices.Contains(wanted, u) {
			wanted = append(wanted, u)
		}
	}
	w.books = map[unit.Unit]turn.Book{}
	if len(wanted) > 0 {
		if w.books, err = svc.Store.Books(ctx, wanted...); err != nil {
			return nil, err
		}
	}
	w.states, w.repo = map[unit.Unit]string{}, p.d.Repo
	if len(wanted) > 0 && p.d.States != nil {
		if w.states, err = p.d.States.States(ctx, wanted); err != nil {
			return nil, err
		}
	}
	return w, nil
}

// ids are the open registry sessions, sorted.
func (w *world) ids() []string {
	out := make([]string, 0, len(w.open))
	for id := range w.open {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// state is what the facts of one session are made of.
type state struct {
	w         *world
	sess      turn.Session
	term      wsdomain.Terminal
	hasTerm   bool
	agent     turns.AgentObservation
	hasAgent  bool
	focused   bool
	unit      unit.Unit
	open      *turn.Turn
	newest    *turn.Turn
	idleSince time.Time
	// unread counts the gates whose answers were noticed to the session and its agent has not read; unreadSince is when the oldest
	// notice reached it.
	unread      int
	unreadSince time.Time
	// transcriptGone is a known transcript file of the session that no longer exists.
	transcriptGone bool
}

func (w *world) state(h string) *state {
	s := &state{w: w}
	sess := w.open[h]
	s.term, s.hasTerm = w.terminals[h]
	s.sess = sess
	if s.hasTerm {
		s.agent, s.hasAgent = turns.AgentOf(w.agents, sess, turns.Terminal{Session: h, Manager: s.term.Manager, Handle: s.term.Handle,
			Key: s.term.TabID, Title: s.term.Title, Agent: s.term.Agent, LastOutput: s.term.LastOutput})
	}
	s.focused = sess.WorkspaceID != "" && slices.ContainsFunc(w.agents, func(a turns.AgentObservation) bool { return a.UserActive && a.WorkspaceID == sess.WorkspaceID })
	if u, ok := w.units[h]; ok {
		s.unit = u
		b := w.books[u]
		s.open = openTurn(&b, h)
		s.newest, _ = b.OfSession(h)
		s.unread, s.unreadSince = unreadOf(&b, h)
	}
	s.transcriptGone = sess.State() == turn.SessionDormant && w.transcripts[sess.ID] != "" && !w.p.d.Exists(w.transcripts[sess.ID])
	s.idleSince = sess.IdleSince
	if s.idleSince.IsZero() && !sess.Managed && s.hasAgent && s.agent.State == turn.AgentDone {
		s.idleSince = s.agent.StateSince
	}
	return s
}

// unreadOf counts the gates whose answers to the handle's turns reached it by a notice and its agent has not
// read, an answer stored before answers named their gate counting alone, and when the oldest notice reached it.
func unreadOf(b *turn.Book, handle string) (int, time.Time) {
	gates := map[int64]bool{}
	var n int
	var since time.Time
	for _, a := range b.Answers {
		i := slices.IndexFunc(b.Turns, func(t turn.Turn) bool { return t.Seq == a.TurnSeq })
		if i < 0 || b.Turns[i].Session != handle || !a.ReadAt.IsZero() || !a.Route.Noticed() {
			continue
		}
		if since.IsZero() || a.NoticedAt.Before(since) {
			since = a.NoticedAt
		}
		if a.Gate != 0 && gates[a.Gate] {
			continue
		}
		gates[a.Gate] = true
		n++
	}
	return n, since
}

// openTurn is the handle's newest open turn: started on it, or sent to it
// and not started yet.
func openTurn(b *turn.Book, handle string) *turn.Turn {
	for i := len(b.Turns) - 1; i >= 0; i-- {
		t := &b.Turns[i]
		if t.State.Open() && (t.Session == handle || (t.State == turn.Sent && t.SentTo == handle)) {
			return t
		}
	}
	return nil
}

func (s *state) listed() bool { return s.hasTerm && s.term.Usable }

func (s *state) facts(now time.Time, pf turns.PromptFacts, processGone bool) workflow.Facts {
	w := s.w
	f := workflow.Facts{
		"session.state":                 string(s.sess.State()),
		"session.manager":               s.sess.Manager,
		"session.managed":               s.sess.Managed,
		"session.listed":                s.listed(),
		"session.orphaned":              s.hasTerm && !s.term.Usable,
		"session.agent_state":           "",
		"session.user_active":           s.focused,
		"session.user_typed_after_turn": pf.TypedAfterTurn,
		"session.prompt_knowable":       pf.Knowable,
		"session.prompted_while_idle":   pf.PromptedWhileIdle,
		"session.open_turn":             "",
		"session.newest_state":          "",
		"session.newest_intent":         "",
		"session.closes_when_done":      false,
		"session.idle_for":              time.Duration(0),
		"session.unread_gates":          s.unread,
		"session.unread_since":          time.Time{},
		"session.unread_for":            time.Duration(0),
		"session.pr_state":              w.states[s.unit],
		"session.duplicate":             s.duplicate(),
		"session.worktree_gone":         s.worktreeGone(),
		"session.transcript_gone":       s.transcriptGone,
		"session.closed_by_manager":     w.closedByManager[s.sess.ID],
		"session.process_gone":          processGone,
		"session.fingerprint":           s.fingerprint(),
		"session.repo":                  w.repoOf(s.unit),
		"session.name":                  s.name(),
	}
	if s.hasAgent {
		f["session.agent_state"] = s.agent.State.String()
	}
	if s.open != nil {
		f["session.open_turn"] = string(s.open.State)
	}
	if t := s.newest; t != nil {
		f["session.newest_state"] = string(t.State)
		f["session.newest_intent"] = string(t.Intent)
		f["session.closes_when_done"] = w.p.d.Turns.Intents != nil && w.p.d.Turns.Intents.ClosesWhenDone(string(t.Intent))
		if born := cmp.Or(t.SentAt, t.StartedAt); !born.IsZero() {
			f["session.newest_age"] = max(0, now.Sub(born))
		}
	}
	if s.unread > 0 {
		f["session.unread_since"], f["session.unread_for"] = s.unreadSince, max(0, now.Sub(s.unreadSince))
	}
	if !s.idleSince.IsZero() {
		f["session.idle_since"] = s.idleSince
		f["session.idle_for"] = max(0, now.Sub(s.idleSince))
	}
	return f
}

// duplicate marks a listed open session resuming the same agent session as
// another one, unless it is focused or the user prompted it; the oldest one
// stays when none of them is.
func (s *state) duplicate() bool {
	if !s.listed() || s.sess.AgentSession == "" || s.kept() {
		return false
	}
	w := s.w
	var group []*state
	for h, o := range w.open {
		if h != s.sess.ID && o.AgentSession == s.sess.AgentSession {
			if other := w.state(h); other.listed() {
				group = append(group, other)
			}
		}
	}
	if len(group) == 0 {
		return false
	}
	if slices.ContainsFunc(group, (*state).kept) {
		return true
	}
	return slices.ContainsFunc(group, func(o *state) bool { return older(o.sess, s.sess) })
}

// kept is a session a duplicate never closes: focused, or prompted by the
// user since it started.
func (s *state) kept() bool {
	return s.focused || (!s.sess.UserPromptAt.IsZero() && !s.sess.UserPromptAt.Before(s.sess.StartedAt))
}

func older(a, b turn.Session) bool {
	return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.ID, b.ID)) < 0
}

// name is what people call the session: its workspace's display name, else
// its worktree's folder, else its terminal's title, else its id.
func (s *state) name() string {
	ws := s.w.spaces[s.sess.WorkspaceID]
	folder := ""
	if path := cmp.Or(s.sess.Worktree, ws.Path); path != "" {
		folder = filepath.Base(path)
	}
	return cmp.Or(ws.DisplayName, folder, s.term.Title, s.sess.ID)
}

// worktreeGone stats only local paths: a listed workspace on this host, or
// the absolute worktree of a session whose workspace a complete listing lacks.
func (s *state) worktreeGone() bool {
	path := s.sess.Worktree
	if ws, listed := s.w.spaces[s.sess.WorkspaceID]; listed {
		if !ws.Local() {
			return false
		}
		path = cmp.Or(path, ws.Path)
	} else if !s.w.snap.WorkspacesComplete(s.sess.Manager) || !filepath.IsAbs(path) {
		return false
	}
	return !s.w.p.d.Exists(path)
}

// fingerprint is id:state:idle-since:newest-seq, so a session's item is the
// same while it stays in one state, idle, and its book does not move.
func (s *state) fingerprint() string {
	since := ""
	if !s.idleSince.IsZero() {
		since = s.idleSince.Format(time.RFC3339Nano)
	}
	var seq int64
	if s.newest != nil {
		seq = s.newest.Seq
	}
	return s.sess.ID + ":" + string(s.sess.State()) + ":" + since + ":" + strconv.FormatInt(seq, 10)
}

func (w *world) repoOf(u unit.Unit) string {
	if w.repo == nil {
		return ""
	}
	return w.repo(u)
}
