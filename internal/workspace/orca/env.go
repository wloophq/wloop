package orca

const (
	HandleVar   = "ORCA_TERMINAL_HANDLE"
	PaneVar     = "ORCA_PANE_KEY"
	WorktreeVar = "ORCA_WORKTREE_ID"
	// ChatVar is set in a chat's process, whose session ChatIDVar names.
	ChatVar   = "ORCA_STRUCTURED_SESSION"
	ChatIDVar = "ORCA_AGENT_SESSION_ID"
)

// SessionEnv reads the identity Orca gives the session of a terminal or a chat.
type SessionEnv struct{}

func (SessionEnv) Handle(getenv func(string) string) string {
	if h := getenv(HandleVar); h != "" {
		return h
	}
	return chatHandleOf(getenv)
}

// Pane is a terminal's pane key, and a chat's handle, as Panes lists it.
func (SessionEnv) Pane(getenv func(string) string) string {
	if getenv(HandleVar) != "" {
		return getenv(PaneVar)
	}
	if h := chatHandleOf(getenv); h != "" {
		return h
	}
	return getenv(PaneVar)
}

func (SessionEnv) WorktreeID(getenv func(string) string) string { return getenv(WorktreeVar) }

func chatHandleOf(getenv func(string) string) string {
	id := getenv(ChatIDVar)
	if id == "" || getenv(ChatVar) == "" {
		return ""
	}
	return chatPrefix + id
}
