package workspace

import (
	"slices"
	"time"

	"github.com/wloophq/wloop/internal/domain/turn"
)

// Part names one listing of a Snapshot; parts combine as a bit set.
type Part uint8

const (
	PartRepos Part = 1 << iota
	PartWorkspaces
	PartPanes
	PartTerminals

	PartMutable = PartWorkspaces | PartPanes | PartTerminals
	PartAll     = PartRepos | PartMutable
)

// Scope is which hosts a listing covered. Complete is false when a host was omitted, the
// listing was truncated or the manager was not ready: absence from it proves nothing.
type Scope struct {
	Hosts    []string
	Complete bool
	// RuntimeID is the manager instance that answered; it changes on restart.
	RuntimeID string
	// Epoch is the manager's renderer graph epoch, which changes when the app's
	// windows restart and reattach their processes while RuntimeID stays; ""
	// when unknown or the graph is not ready.
	Epoch string
	// Workspaces are the ids a listing of panes looked into: an agent of any
	// other workspace is not listed.
	Workspaces []string
}

// Pane is one agent the manager sees in a workspace. A Pane with no State is no agent: it
// marks the workspace open in the app while no agent runs there.
type Pane struct {
	Manager     string
	WorkspaceID string
	// Pane is "<tab-id>:<leaf-id>" for a terminal of Orca; opaque to readers.
	Pane  string
	State turn.AgentState
	// StateSince is when the agent entered State; a repaint does not move it.
	StateSince  time.Time
	LastMessage string
	// UserActive means the workspace is the one open in the app.
	UserActive bool
	// Process is the agent's process when it runs in no terminal, which the
	// terminal listing then leaves out; zero for an agent in a terminal.
	Process Terminal
}

// Agent reports whether p is an agent rather than the open-workspace mark.
func (p Pane) Agent() bool { return p.State != turn.AgentState{} }

// Terminal is a process the manager lists, usable or not: a terminal, or an
// agent the app runs in none.
type Terminal struct {
	Manager                                  string
	Handle, WorkspaceID, TabID, Title, Agent string
	LastOutput                               time.Time
	// Usable is connected, writable and not orphaned.
	Usable bool
	// Orphaned is a process no window of the app shows any longer.
	Orphaned bool
}

// Snapshot is one generation of the manager's listings. Readers never modify its slices.
type Snapshot struct {
	// Gen increases by one each time a reloaded part's projection differs from the one it
	// replaces. Projections: Repos and Workspaces all fields, Panes without LastMessage
	// and their process's LastOutput, Terminals without LastOutput.
	Gen            uint64
	Repos          []Repo
	Workspaces     []Workspace
	Panes          []Pane
	Terminals      []Terminal
	WorkspaceScope Scope
	PaneScope      Scope
	TerminalScope  Scope
	// Scopes are each manager's own scopes in a snapshot merged from several;
	// nil in one manager's snapshot.
	Scopes map[string]Scopes
	// Loaded is the set of parts this snapshot holds; ReadAt is when each was read.
	Loaded Part
	ReadAt map[Part]time.Time
}

// Scopes are one manager's scopes.
type Scopes struct{ Workspaces, Terminals Scope }

// WorkspacesComplete says whether the listing holds every workspace of manager.
func (s *Snapshot) WorkspacesComplete(manager string) bool {
	if sc, ok := s.Scopes[manager]; ok {
		return sc.Workspaces.Complete
	}
	return s.WorkspaceScope.Complete
}

// TerminalsComplete says whether the listing holds every terminal of manager.
func (s *Snapshot) TerminalsComplete(manager string) bool {
	if sc, ok := s.Scopes[manager]; ok {
		return sc.Terminals.Complete
	}
	return s.TerminalScope.Complete
}

func (s *Snapshot) Workspace(id string) (Workspace, bool) {
	for _, w := range s.Workspaces {
		if w.ID == id {
			return w, true
		}
	}
	return Workspace{}, false
}

// Activity is each workspace's agents folded together, keyed by workspace id.
func (s *Snapshot) Activity() map[string]Activity {
	return ActivityOf(s.Panes)
}

// ActivityOf folds panes into the activity of each workspace they belong to.
func ActivityOf(panes []Pane) map[string]Activity {
	out := make(map[string]Activity)
	for _, p := range panes {
		a := out[p.WorkspaceID]
		a.UserActive = a.UserActive || p.UserActive
		if p.Agent() {
			a.States = append(a.States, p.State)
			switch p.State {
			case turn.AgentWorking:
				a.Busy = true
			case turn.AgentWaiting:
				a.Busy, a.Waiting = true, true
			}
		}
		out[p.WorkspaceID] = a
	}
	return out
}

// Processes is the listed terminals and the processes of the agents in none;
// it takes PartPanes and PartTerminals.
func (s *Snapshot) Processes() []Terminal {
	out := slices.Clone(s.Terminals)
	for _, p := range s.Panes {
		if p.Process.Handle != "" {
			out = append(out, p.Process)
		}
	}
	return out
}

// TerminalsOf is the workspace's usable processes, in listing order.
func (s *Snapshot) TerminalsOf(workspaceID string) []Terminal {
	var out []Terminal
	for _, t := range s.Processes() {
		if t.WorkspaceID == workspaceID && t.Usable {
			out = append(out, t)
		}
	}
	return out
}

func (s *Snapshot) Terminal(handle string) (Terminal, bool) {
	for _, t := range s.Processes() {
		if t.Handle == handle {
			return t, true
		}
	}
	return Terminal{}, false
}
