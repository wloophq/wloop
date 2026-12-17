package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wloophq/wloop/internal/config"
	"github.com/wloophq/wloop/internal/core/turns"
	"github.com/wloophq/wloop/internal/domain/usage"
	"github.com/wloophq/wloop/internal/meter"
	"github.com/wloophq/wloop/internal/profile"
	src "github.com/wloophq/wloop/pkg/plugin/source"
)

func TestAPluginsProfileReadsItsBundledLayerUnderTheUsers(t *testing.T) {
	profile.UsePlugins(nil)
	t.Cleanup(func() { profile.UsePlugins(nil) })
	const prompt = "prompts/slack-extraction.md"
	user := t.TempDir()
	cfg := config.Config{Profile: user}
	read := pluginProfile("slack", func() config.Config { return cfg })

	shipped, err := read(context.Background(), prompt)
	if err != nil || !strings.Contains(string(shipped), "{{") {
		t.Fatalf("the bundled layer's prompt: %v %.40q", err, shipped)
	}
	if _, err := read(context.Background(), "tools.toml"); err != nil {
		t.Errorf("the bundled layer's tools.toml: %v", err)
	}

	mine := filepath.Join(user, profile.PluginsDir, "slack", "prompts")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "slack-extraction.md"), []byte("my prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := read(context.Background(), prompt); err != nil || string(got) != "my prompt" {
		t.Errorf("the user's prompt: %v %q", err, got)
	}
}

func TestAPluginsPredicateHoldsAsTheUsersLayerSetsIt(t *testing.T) {
	user := t.TempDir()
	dir := filepath.Join(user, profile.PluginsDir, "github")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "predicates.toml"), []byte(`reviewer_required = "!(pr.owner in ['solo', 'lone'])"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Profile: user}
	e := &Env{StateDir: t.TempDir(), LoadConfig: func() (config.Config, error) { return cfg, nil }}
	got, err := e.pluginHolds("github")(context.Background(), "reviewer_required",
		[]map[string]any{{"pr.owner": "solo"}, {"pr.owner": "lone"}, {"pr.owner": 7}, {"pr.owner": "acme"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0] != (src.Holding{}) || got[1] != (src.Holding{}) || got[2].Err == "" || got[3] != (src.Holding{Holds: true}) {
		t.Errorf("holdings %+v, want solo and lone false, the bad set alone failing, acme true", got)
	}
}

type askOnlyAgent struct {
	turns.Agent
	asker turns.Asker
}

func (a askOnlyAgent) Asker(string, map[turns.Tier]string) (turns.Asker, error) { return a.asker, nil }

type spawnAsker struct{}

func (spawnAsker) Ask(ctx context.Context, _ turns.Ask) (turns.Answer, error) {
	meter.Add(ctx, meter.Sample{Res: meter.Agent, Op: "ask", Spawn: true})
	return turns.Answer{JSON: []byte(`{}`)}, nil
}

func TestAPluginsAskIsMeteredUnderTheScopeItNames(t *testing.T) {
	reg := meter.NewRegistry(nil)
	cfg := config.Config{Agent: "fake"}
	e := &Env{StateDir: t.TempDir(), meter: reg, LoadConfig: func() (config.Config, error) { return cfg, nil },
		Agents: map[string]turns.Agent{"fake": askOnlyAgent{asker: spawnAsker{}}}}
	if _, err := e.pluginAsk("slack")(context.Background(), src.AskRequest{Prompt: "p", MeterScope: "job:extract:slack"}); err != nil {
		t.Fatal(err)
	}
	for _, tot := range reg.Totals() {
		if tot.Name == "job:extract:slack" {
			if got := tot.Tally.Total(meter.Agent); got.Spawns != 1 || tot.Runs != 0 {
				t.Fatalf("job:extract:slack %+v runs %d, want one agent spawn and no run of its own", got, tot.Runs)
			}
			return
		}
	}
	t.Fatalf("no job:extract:slack scope in %+v", reg.Totals())
}

// answeringAsker answers ans and keeps the last call it got; it reads the system part apart, as claude does.
type answeringAsker struct {
	got *turns.Ask
	ans turns.Answer
}

func (answeringAsker) ReadsSystem() {}

func (a answeringAsker) Ask(_ context.Context, q turns.Ask) (turns.Answer, error) {
	*a.got = q
	return a.ans, nil
}

func TestAPluginsAskCarriesItsSystemPartAndReportsTheCacheTokens(t *testing.T) {
	cfg := config.Config{Agent: "fake"}
	var got turns.Ask
	a := answeringAsker{got: &got, ans: turns.Answer{JSON: []byte(`{}`), Tokens: &usage.Tokens{Input: 10, Output: 5, CacheRead: 3000, CacheWrite: 800}}}
	e := &Env{StateDir: t.TempDir(), LoadConfig: func() (config.Config, error) { return cfg, nil },
		Agents: map[string]turns.Agent{"fake": askOnlyAgent{asker: a}}}
	res, err := e.pluginAsk("slack")(context.Background(), src.AskRequest{System: "rules", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if got.System != "rules" || got.Prompt != "p" {
		t.Errorf("the agent was asked %+v, want the plugin's system part and prompt", got)
	}
	if res.Tokens != 15 || res.CacheReadTokens != 3000 || res.CacheWriteTokens != 800 {
		t.Errorf("tokens %d, cache read %d, cache write %d; want 15, 3000 and 800", res.Tokens, res.CacheReadTokens, res.CacheWriteTokens)
	}
}

type overBudgetAsker struct{}

func (overBudgetAsker) Ask(context.Context, turns.Ask) (turns.Answer, error) {
	return turns.Answer{}, fmt.Errorf("%w: claude: Reached maximum budget ($0.3)", turns.ErrOverBudget)
}

func TestAPluginsAskOverItsBudgetFailsWithTheProtocolsError(t *testing.T) {
	cfg := config.Config{Agent: "fake"}
	e := &Env{StateDir: t.TempDir(), LoadConfig: func() (config.Config, error) { return cfg, nil },
		Agents: map[string]turns.Agent{"fake": askOnlyAgent{asker: overBudgetAsker{}}}}
	_, err := e.pluginAsk("slack")(context.Background(), src.AskRequest{Prompt: "p", MaxCostUSD: 0.3})
	if !errors.Is(err, src.ErrOverBudget) || err.Error() != "the call ran over its budget: claude: Reached maximum budget ($0.3)" {
		t.Fatalf("err %v, want src.ErrOverBudget with the agent's reason once", err)
	}
}
