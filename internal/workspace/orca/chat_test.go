package orca

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/turn"
	wsdomain "github.com/wloophq/wloop/internal/domain/workspace"
)

const (
	chatHandle = "orca_session_id:3540ecf3-47c3-4876-b825-81bf5d6b3595"
	chatPs     = `{"ok":true,"result":{"worktrees":[
		{"worktreeId":"a","isActive":false,"agents":[
			{"paneKey":"tab-1:leaf-1","address":"term_x","state":"done","agentType":"claude","updatedAt":1760000000000},
			{"paneKey":"structured-agent-session-3540ecf3-47c3-4876-b825-81bf5d6b3595:leaf-2","address":"` + chatHandle + `","state":"working","stateStartedAt":1760000050000,"agentType":"claude","conversationName":"Review the API","updatedAt":1760000060000,"lastAssistantMessage":"on it"}]},
		{"worktreeId":"b","isActive":false,"agents":[{"paneKey":"structured-agent-session-other:leaf-1","address":"orca_session_id:other","state":"done","agentType":"claude","updatedAt":1760000090000}]}
	]}}`
	oneTerminal = `{"ok":true,"result":{"terminals":[{"handle":"term_x","worktreeId":"a","tabId":"tab-1","agentIdentity":"claude","connected":true,"writable":true,"lastOutputAt":1760000000000}]}}`
	noAgents    = `{"ok":true,"result":{"worktrees":[]}}`
)

func TestPanesCarryTheProcessOfAChat(t *testing.T) {
	panes, err := canned{"worktree ps": chatPs}.manager().Panes(context.Background())
	if err != nil || len(panes) != 3 {
		t.Fatalf("panes = %+v, %v", panes, err)
	}
	if panes[0].Pane != "tab-1:leaf-1" || panes[0].Process != (wsdomain.Terminal{}) {
		t.Errorf("an agent in a terminal, which the terminal list has = %+v", panes[0])
	}
	want := wsdomain.Pane{WorkspaceID: "a", Pane: chatHandle, State: turn.AgentWorking, StateSince: time.UnixMilli(1760000050000), LastMessage: "on it",
		Process: wsdomain.Terminal{Handle: chatHandle, WorkspaceID: "a", TabID: chatHandle, Title: "Review the API", Agent: "claude",
			LastOutput: time.UnixMilli(1760000060000), Usable: true}}
	if panes[1] != want {
		t.Errorf("chat = %+v\nwant   %+v", panes[1], want)
	}
}

func TestLiveAgentSessionFindsAChat(t *testing.T) {
	for name, terminals := range map[string]string{"beside an older terminal": oneTerminal, "alone": `{"ok":true,"result":{"terminals":[]}}`} {
		t.Run(name, func(t *testing.T) {
			m := canned{"terminal list": terminals, "worktree ps": chatPs}.manager()
			s, ok, err := m.LiveAgentSession(context.Background(), "a", "claude")
			if err != nil || !ok || s.Handle != chatHandle || !s.LastOutput.Equal(time.UnixMilli(1760000060000)) {
				t.Fatalf("LiveAgentSession = %+v, %v, %v", s, ok, err)
			}
			if _, ok, err := m.LiveAgentSession(context.Background(), "a", "codex"); ok || err != nil {
				t.Fatalf("a claude chat answered for codex: %v, %v", ok, err)
			}
		})
	}
}

func TestLiveAgentSessionFailsWhenTheChatsCannotBeRead(t *testing.T) {
	m := canned{"terminal list": oneTerminal, "worktree ps": `{"ok":false,"error":{"code":"runtime_unavailable","message":"gone"}}`}.manager()
	if s, ok, err := m.LiveAgentSession(context.Background(), "a", "claude"); err == nil {
		t.Fatalf("LiveAgentSession = %+v, %v, nil; want an error: a chat may be running", s, ok)
	}
}

func TestSendPromptToAChat(t *testing.T) {
	for name, c := range map[string]struct {
		reply string
		want  bool
		err   string
	}{
		"an idle chat":   {`{"ok":true,"result":{"status":"accepted","receipt":{"delivery":"admitted_submitted"}}}`, true, ""},
		"a busy chat":    {`{"ok":true,"result":{"status":"accepted","receipt":{"delivery":"admitted_queued"}}}`, true, ""},
		"a refused send": {`{"ok":true,"result":{"status":"refused","code":"agent_not_chat","message":"this agent runs in a terminal"}}`, false, "this agent runs in a terminal"},
		"a failed send":  {`{"ok":false,"error":{"code":"operation_unknown","message":"the reply was lost"}}`, false, "the reply was lost"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &recorder{canned: canned{"agent send": c.reply}}
			got, err := (&Manager{R: r, RPC: r}).SendPrompt(context.Background(), chatHandle, "/review x", false)
			if got != c.want || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Fatalf("SendPrompt = %v, %v; want %v, %q", got, err, c.want, c.err)
			}
			if want := []string{"agent send --id " + chatHandle + " --text /review x --json"}; !slices.Equal(r.calls, want) {
				t.Errorf("calls = %q, want %q", r.calls, want)
			}
		})
	}
}

func TestAChatAlwaysTakesInput(t *testing.T) {
	r := &recorder{}
	if idle, err := (&Manager{R: r, RPC: r}).WaitIdle(context.Background(), chatHandle, time.Minute); err != nil || !idle || len(r.calls) != 0 {
		t.Fatalf("WaitIdle = %v, %v, calls %q; want true without asking Orca", idle, err, r.calls)
	}
}

func TestCloseAndFocusAChat(t *testing.T) {
	r := &recorder{canned: canned{"agentSession close": okEmpty, "agentSession reveal": okEmpty, "terminal list": oneTerminal, "worktree ps": chatPs}}
	m := &Manager{R: r, RPC: r}
	if err := m.CloseTerminal(context.Background(), chatHandle); err != nil {
		t.Fatal(err)
	}
	if err := m.Focus(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(chatHandle, "orca_session_id:")
	if first, last := r.calls[0], r.calls[len(r.calls)-1]; first != `rpc agentSession.close {"sessionId":"`+id+`"}` || last != `rpc agentSession.reveal {"sessionId":"`+id+`"}` {
		t.Errorf("calls = %q", r.calls)
	}
}

func TestReadScreenRefusesAChat(t *testing.T) {
	r := &recorder{}
	if _, err := (&Manager{R: r, RPC: r}).ReadScreen(context.Background(), chatHandle); err == nil || len(r.calls) != 0 {
		t.Fatalf("ReadScreen of a chat = %v, calls %q; want an error without asking Orca", err, r.calls)
	}
}

func TestSessionEnvReadsAChat(t *testing.T) {
	id := strings.TrimPrefix(chatHandle, "orca_session_id:")
	for name, c := range map[string]struct {
		env          map[string]string
		handle, pane string
	}{
		"a chat":                          {map[string]string{"ORCA_STRUCTURED_SESSION": "1", "ORCA_AGENT_SESSION_ID": id}, chatHandle, chatHandle},
		"a terminal opened inside a chat": {map[string]string{"ORCA_STRUCTURED_SESSION": "1", "ORCA_AGENT_SESSION_ID": id, "ORCA_TERMINAL_HANDLE": "term_1", "ORCA_PANE_KEY": "tab:leaf"}, "term_1", "tab:leaf"},
		"an agent session in no chat":     {map[string]string{"ORCA_AGENT_SESSION_ID": id}, "", ""},
		"a chat with no id":               {map[string]string{"ORCA_STRUCTURED_SESSION": "1"}, "", ""},
	} {
		getenv := func(k string) string { return c.env[k] }
		if h, p := (SessionEnv{}).Handle(getenv), (SessionEnv{}).Pane(getenv); h != c.handle || p != c.pane {
			t.Errorf("%s: handle %q, pane %q; want %q, %q", name, h, p, c.handle, c.pane)
		}
	}
}
