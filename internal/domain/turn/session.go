package turn

import (
	"time"

	"github.com/wloophq/wloop/internal/domain/unit"
)

// Session is an agent's durable conversation in one worktree, identified by the
// id the loop minted for it. Manager owns it; Handle is the manager's address of
// its live process, "" while the session is dormant.
type Session struct {
	ID, Pane, AgentSession, WorkspaceID, Worktree, Home string
	Manager, Handle, Agent                              string
	// LastHandle is the newest handle the manager gave the session, open or
	// ended: a dormant session's address to wake it by.
	LastHandle                            string
	Managed                               bool
	StartedAt, MCPAt, IdleSince, ClosedAt time.Time
	// TypedAt and TypedLine are the loop's last turn typed into the session;
	// the prompt hook sets PromptSeenAt on every prompt, TypedTakenAt on that
	// line, which a busy agent takes later than it was typed, and UserPromptAt
	// on any other.
	TypedAt      time.Time
	TypedLine    string
	TypedTakenAt time.Time
	UserPromptAt time.Time
	PromptSeenAt time.Time
	Unit         unit.Unit `json:",omitzero"`
}

// MCPGrace is how long before a session's latest start its MCP initialize may
// arrive and still count for that start.
const MCPGrace = 15 * time.Second

// Capable says whether the session's current process has the loop's MCP
// server: an initialize no earlier than MCPGrace before its latest start.
func (s Session) Capable() bool {
	return !s.MCPAt.IsZero() && !s.StartedAt.After(s.MCPAt.Add(MCPGrace))
}

type SessionState string

const (
	// SessionActive has a live process.
	SessionActive SessionState = "active"
	// SessionDormant has no process; its manager can wake it.
	SessionDormant SessionState = "dormant"
	// SessionClosed is over: its worktree or transcript is gone, or it was closed on purpose.
	SessionClosed SessionState = "closed"
)

// SessionStates are every state a session takes.
var SessionStates = []SessionState{SessionActive, SessionDormant, SessionClosed}

func (s Session) State() SessionState {
	switch {
	case !s.ClosedAt.IsZero():
		return SessionClosed
	case s.Handle != "":
		return SessionActive
	}
	return SessionDormant
}

// IsSession says whether u is a session.
func IsSession(u unit.Unit) bool { return u.Provider == unit.Session }

// SessionUnit is the unit of session id.
func SessionUnit(id string) unit.Unit { return unit.Unit{Provider: unit.Session, Key: id} }

// SessionCodec is the unit codec of provider "session".
type SessionCodec struct{}

func (SessionCodec) Provider() unit.ProviderID { return unit.Session }

func (SessionCodec) Valid(key string) error { return unit.OpaqueCodec{ID: unit.Session}.Valid(key) }

// LoopLineAt is when the loop's last typed line reached the agent: when the
// agent took it, or when it was typed while the agent has not taken it yet.
func (s Session) LoopLineAt() time.Time {
	if s.TypedTakenAt.After(s.TypedAt) {
		return s.TypedTakenAt
	}
	return s.TypedAt
}

// UserDriven says whether the user drives the session: the loop never typed
// into it, or the user prompted it after the loop's last typed line, whatever
// turn of the loop still runs in it.
func (s Session) UserDriven() bool {
	return s.TypedAt.IsZero() || s.UserPromptAt.After(s.LoopLineAt())
}
