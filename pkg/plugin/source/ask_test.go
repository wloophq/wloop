package source_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/wloophq/wloop/pkg/plugin"
	"github.com/wloophq/wloop/pkg/plugin/plugintest"
	"github.com/wloophq/wloop/pkg/plugin/source"
	"github.com/wloophq/wloop/pkg/plugin/source/sourcetest"
)

// asker is a source whose tool call asks the host's agent the request in its arguments.
type asker struct{ *sourcetest.Stub }

func (s asker) CallTool(ctx context.Context, call source.ToolCall) (source.ToolResult, error) {
	var req source.AskRequest
	if err := json.Unmarshal(call.Args, &req); err != nil {
		return source.ToolResult{}, err
	}
	ans, err := s.Host().Ask(ctx, req)
	return source.ToolResult{Answer: ans.Text}, err
}

func askThrough(t *testing.T, c *source.Client, req source.AskRequest) {
	t.Helper()
	args, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CallTool(t.Context(), source.ToolCall{Tool: "ask", Args: args}); err != nil {
		t.Fatal(err)
	}
}

// launchUnder starts src under a host that advertises caps, as a host of that version does.
func launchUnder(t *testing.T, src source.Source, host source.Host, caps []string) *source.Client {
	t.Helper()
	l := plugintest.NewLauncher(t)
	l.Add("pulls", map[plugin.Kind]plugin.Impl{source.Kind: source.New(src)})
	p, err := l.Launch(t.Context(), plugin.Spec{ID: "pulls", Kinds: []plugin.Kind{source.Kind}})
	if err != nil {
		t.Fatal(err)
	}
	k, err := p.Kind(source.Kind)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := source.ServeHost(k, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = k.Stop(context.Background())
		hs.Close()
	})
	if err := k.Start(t.Context(), plugin.StartRequest{StateDir: t.TempDir(), HostBroker: hs.ID(), HostFeatures: caps}); err != nil {
		t.Fatal(err)
	}
	return source.NewClient(k)
}

func TestAHostThatReadsNoSystemPartGetsItAtTheHeadOfThePrompt(t *testing.T) {
	rec := &recorder{}
	askThrough(t, launchUnder(t, asker{sourcetest.NewStub()}, rec.host(), nil), source.AskRequest{System: "the rules", Prompt: "the conversation"})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.asks) != 1 || rec.asks[0].System != "" || rec.asks[0].Prompt != "the rules\n\nthe conversation" {
		t.Errorf("an older host got %+v, want the rules at the head of the prompt", rec.asks)
	}
}

func TestAHostThatReadsTheSystemPartGetsItApart(t *testing.T) {
	rec := &recorder{}
	askThrough(t, sourcetest.Launch(t, "pulls", asker{sourcetest.NewStub()}, rec.host()), source.AskRequest{System: "the rules", Prompt: "the conversation"})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.asks) != 1 || rec.asks[0].System != "the rules" || rec.asks[0].Prompt != "the conversation" {
		t.Errorf("the host got %+v, want the rules apart", rec.asks)
	}
}

func TestTheSplitOfAnOlderPluginsTemplateNeverReachesTheAgent(t *testing.T) {
	rec := &recorder{}
	c := sourcetest.Launch(t, "pulls", asker{sourcetest.NewStub()}, rec.host())
	askThrough(t, c, source.AskRequest{Prompt: "the rules\n" + source.SystemEnd + "\nthe conversation"})
	askThrough(t, c, source.AskRequest{System: "the rules", Prompt: "the conversation quotes " + source.SystemEnd})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.asks) != 2 || rec.asks[0].Prompt != "the rules\n\nthe conversation" {
		t.Errorf("an older plugin's prompt reached the agent as %+v", rec.asks)
	}
	if rec.asks[1].Prompt != "the conversation quotes "+source.SystemEnd {
		t.Errorf("a prompt with its own system part changed: %q", rec.asks[1].Prompt)
	}
}
