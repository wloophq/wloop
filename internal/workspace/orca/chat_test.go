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
	theChat = "orca_session_id:3540ecf3-47c3-4876-b825-81bf5d6b3595"
	chatPs  = `{"ok":true,"result":{"worktrees":[
		{"worktreeId":"a","isActive":false,"agents":[
			{"paneKey":"tab-1:leaf-1","address":"term_x","state":"done","agentType":"claude","updatedAt":1760000000000},
			{"paneKey":"structured-agent-session-3540ecf3-47c3-4876-b825-81bf5d6b3595:leaf-2","address":"` + theChat + `","state":"working","stateStartedAt":1760000050000,"agentType":"claude","conversationName":"Review the API","updatedAt":1760000060000,"lastAssistantMessage":"on it"}]},
		{"worktreeId":"b","isActive":false,"agents":[{"paneKey":"structured-agent-session-other:leaf-1","address":"orca_session_id:other","state":"done","agentType":"claude","updatedAt":1760000090000}]}
	]}}`
	oneTerminal = `{"ok":true,"result":{"terminals":[{"handle":"term_x","worktreeId":"a","tabId":"tab-1","agentIdentity":"claude","connected":true,"writable":true,"lastOutputAt":1760000000000}]}}`
	noAgents    = `{"ok":true,"result":{"worktrees":[]}}`
)

func TestPanesCarryTheProcessOfAChat(t *testing.T) {
	panes, _, err := canned{"worktree ps": chatPs}.manager().Panes(context.Background())
	if err != nil || len(panes) != 3 {
		t.Fatalf("panes = %+v, %v", panes, err)
	}
	if panes[0].Pane != "tab-1:leaf-1" || panes[0].Process != (wsdomain.Terminal{}) {
		t.Errorf("an agent in a terminal, which the terminal list has = %+v", panes[0])
	}
	want := wsdomain.Pane{WorkspaceID: "a", Pane: theChat, State: turn.AgentWorking, StateSince: time.UnixMilli(1760000050000), LastMessage: "on it",
		Process: wsdomain.Terminal{Handle: theChat, WorkspaceID: "a", TabID: theChat, Agent: "claude",
			LastOutput: time.UnixMilli(1760000060000), Usable: true}}
	if panes[1] != want {
		t.Errorf("chat = %+v\nwant   %+v", panes[1], want)
	}
}

func TestAChatADispatchRunsInKeepsItsChatHandle(t *testing.T) {
	ps := strings.Replace(chatPs, `"address":"`+theChat+`"`, `"address":"structworker_1"`, 1)
	panes, _, err := canned{"worktree ps": ps}.manager().Panes(context.Background())
	if err != nil || panes[1].Process.Handle != theChat || panes[1].Pane != theChat {
		t.Fatalf("panes = %+v, %v", panes, err)
	}
}

func TestPanesSayWhatTheListingCovers(t *testing.T) {
	rows := `"worktrees":[{"worktreeId":"a","agents":[]},{"worktreeId":"b","agents":[]}]`
	for name, c := range map[string]struct {
		fields   string
		complete bool
	}{
		"whole":               {`,"truncated":false,"hostScope":{"hostIds":["local"],"omittedHostIds":[]}`, true},
		"cut short":           {`,"truncated":true,"hostScope":{"hostIds":["local"],"omittedHostIds":[]}`, false},
		"a host left out":     {`,"truncated":false,"hostScope":{"hostIds":["local"],"omittedHostIds":["vm"]}`, false},
		"no word of coverage": {``, false},
	} {
		_, scope, err := canned{"worktree ps": `{"ok":true,"result":{` + rows + c.fields + `},"_meta":{"runtimeId":"r1"}}`}.manager().Panes(context.Background())
		if err != nil || scope.Complete != c.complete || scope.RuntimeID != "r1" || !slices.Equal(scope.Workspaces, []string{"a", "b"}) {
			t.Errorf("%s: scope %+v, %v", name, scope, err)
		}
	}
}

func TestLiveAgentSessionFindsAChat(t *testing.T) {
	for name, terminals := range map[string]string{"beside an older terminal": oneTerminal, "alone": `{"ok":true,"result":{"terminals":[]}}`} {
		t.Run(name, func(t *testing.T) {
			m := canned{"terminal list": terminals, "worktree ps": chatPs}.manager()
			s, ok, err := m.LiveAgentSession(context.Background(), "a", "claude")
			if err != nil || !ok || s.Handle != theChat || !s.LastOutput.Equal(time.UnixMilli(1760000060000)) {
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
		"a failed send":  {`{"ok":false,"error":{"code":"agent_unknown","message":"no agent here","data":{"effectsApplied":false}}}`, false, "no agent here"},
		"a lost reply to a request Orca does not name": {`{"ok":false,"error":{"code":"runtime_unavailable","message":"the reply was lost"}}`, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := &recorder{canned: canned{"agent send": c.reply}}
			got, err := (&Manager{R: r, RPC: r}).SendPrompt(context.Background(), theChat, "/review x", false)
			if got != c.want || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Fatalf("SendPrompt = %v, %v; want %v, %q", got, err, c.want, c.err)
			}
			if want := []string{"agent send --id " + theChat + " --text /review x --json"}; !slices.Equal(r.calls, want) {
				t.Errorf("calls = %q, want %q", r.calls, want)
			}
		})
	}
}

func TestALostReplyIsAskedAgainAndNeverSentTwice(t *testing.T) {
	const (
		lost     = `{"ok":false,"error":{"code":"runtime_timeout","message":"no reply","data":{"orchestrationRequestId":"req-1"}}}`
		accepted = `{"ok":true,"result":{"status":"accepted","receipt":{"delivery":"admitted_submitted"}}}`
	)
	for name, c := range map[string]struct {
		replay string
		want   bool
		err    string
	}{
		"the chat took it":        {accepted, true, ""},
		"still unknown":           {lost, false, ""},
		"no receipt left":         {`{"ok":false,"error":{"code":"retry_not_replayable","message":"no receipt"}}`, false, ""},
		"the chat had refused it": {`{"ok":false,"error":{"code":"agent_busy","message":"refused, nothing was sent"}}`, false, "nothing was sent"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &replies{first: lost, then: c.replay}
			got, err := (&Manager{R: r}).SendPrompt(context.Background(), theChat, "/review x", false)
			if got != c.want || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Fatalf("SendPrompt = %v, %v; want %v, %q", got, err, c.want, c.err)
			}
			send := "agent send --id " + theChat + " --text /review x"
			if want := []string{send + " --json", send + " --retry-request req-1 --json"}; !slices.Equal(r.calls, want) {
				t.Errorf("calls = %q, want %q", r.calls, want)
			}
		})
	}
}

// replies answers a send with first, and its replay with then.
type replies struct {
	first, then string
	calls       []string
}

func (r *replies) Run(_ context.Context, args ...string) ([]byte, error) {
	r.calls = append(r.calls, strings.Join(args, " "))
	if slices.Contains(args, "--retry-request") {
		return []byte(r.then), nil
	}
	return []byte(r.first), nil
}

func TestAChatAlwaysTakesInput(t *testing.T) {
	r := &recorder{}
	if idle, err := (&Manager{R: r, RPC: r}).WaitIdle(context.Background(), theChat, time.Minute); err != nil || !idle || len(r.calls) != 0 {
		t.Fatalf("WaitIdle = %v, %v, calls %q; want true without asking Orca", idle, err, r.calls)
	}
}

func TestCloseAndFocusAChat(t *testing.T) {
	r := &recorder{canned: canned{"agentSession close": okEmpty, "agentSession reveal": okEmpty, "terminal list": oneTerminal, "worktree ps": chatPs}}
	m := &Manager{R: r, RPC: r}
	if err := m.CloseTerminal(context.Background(), theChat); err != nil {
		t.Fatal(err)
	}
	if err := m.Focus(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(theChat, "orca_session_id:")
	if first, last := r.calls[0], r.calls[len(r.calls)-1]; first != `rpc agentSession.close {"sessionId":"`+id+`"}` || last != `rpc agentSession.reveal {"sessionId":"`+id+`"}` {
		t.Errorf("calls = %q", r.calls)
	}
}

func TestReadScreenRefusesAChat(t *testing.T) {
	r := &recorder{}
	if _, err := (&Manager{R: r, RPC: r}).ReadScreen(context.Background(), theChat); err == nil || len(r.calls) != 0 {
		t.Fatalf("ReadScreen of a chat = %v, calls %q; want an error without asking Orca", err, r.calls)
	}
}

func TestSessionEnvReadsAChat(t *testing.T) {
	id := strings.TrimPrefix(theChat, "orca_session_id:")
	for name, c := range map[string]struct {
		env          map[string]string
		handle, pane string
	}{
		"a chat":                          {map[string]string{"ORCA_STRUCTURED_SESSION": "1", "ORCA_AGENT_SESSION_ID": id}, theChat, theChat},
		"a terminal opened inside a chat": {map[string]string{"ORCA_STRUCTURED_SESSION": "1", "ORCA_AGENT_SESSION_ID": id, "ORCA_TERMINAL_HANDLE": "term_1", "ORCA_PANE_KEY": "tab:leaf"}, "term_1", "tab:leaf"},
		"a chat a dispatch runs in":       {map[string]string{"ORCA_STRUCTURED_SESSION": "1", "ORCA_AGENT_SESSION_ID": id, "ORCA_TERMINAL_HANDLE": "structworker_1", "ORCA_PANE_KEY": "structured-agent-session-" + id + ":leaf"}, theChat, theChat},
		"an agent session in no chat":     {map[string]string{"ORCA_AGENT_SESSION_ID": id}, "", ""},
		"a chat with no id":               {map[string]string{"ORCA_STRUCTURED_SESSION": "1"}, "", ""},
	} {
		getenv := func(k string) string { return c.env[k] }
		if h, p := (SessionEnv{}).Handle(getenv), (SessionEnv{}).Pane(getenv); h != c.handle || p != c.pane {
			t.Errorf("%s: handle %q, pane %q; want %q, %q", name, h, p, c.handle, c.pane)
		}
	}
}
