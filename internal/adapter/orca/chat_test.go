package orca_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/adapter/orca"
	"github.com/wloophq/wloop/internal/core/turns"
	"github.com/wloophq/wloop/internal/core/turns/turnstest"
	"github.com/wloophq/wloop/internal/domain/turn"
	"github.com/wloophq/wloop/internal/domain/unit"
	wsdomain "github.com/wloophq/wloop/internal/domain/workspace"
	"github.com/wloophq/wloop/internal/workspace"
	"github.com/wloophq/wloop/internal/workspace/orca/orcatest"
)

func TestAChatIsASessionLikeATerminals(t *testing.T) {
	const wt = "r1::/wt/x"
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	chat := func(id, state string) orcatest.Agent {
		return orcatest.Agent{Chat: id, Kind: "claude", State: state, Title: "Talk " + id, UpdatedAt: now.UnixMilli()}
	}
	rt := orcatest.Start(t, orcatest.World{
		Repos: []orcatest.Repo{{ID: "r1", Path: "/src/api"}},
		Worktrees: []orcatest.Worktree{{ID: wt, RepoID: "r1", Path: "/wt/x", Agents: []orcatest.Agent{
			{Pane: "tab-a:leaf-1", State: "done"}, chat("one", "working"), chat("two", "done")}}},
		Terminals: []orcatest.Terminal{{Handle: "term-a", WorktreeID: wt, TabID: "tab-a", Title: "claude", Agent: "claude", LastOutputAt: now.UnixMilli()}},
	})
	a := orca.New(rt.Manager(), orca.Columns{}, func(context.Context) (map[unit.Unit]orca.Link, error) { return nil, nil })
	reg := turnstest.NewRegistry()
	one, two := orcatest.ChatHandle("one"), orcatest.ChatHandle("two")
	for id, handle := range map[string]string{"s-a": "term-a", "s-one": one, "s-two": two} {
		reg.Put(turn.Session{ID: id, Manager: "orca", Handle: handle, WorkspaceID: wt})
	}
	sessions := turns.NewRouter(reg, a)
	ctx := context.Background()

	terms, err := sessions.Terminals(ctx, wt)
	if err != nil || len(terms) != 3 {
		t.Fatalf("terminals = %+v, %v", terms, err)
	}
	agents, err := sessions.Agents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for session, want := range map[string]turn.AgentState{"s-a": turn.AgentDone, "s-one": turn.AgentWorking, "s-two": turn.AgentDone} {
		i := slices.IndexFunc(terms, func(x turns.Terminal) bool { return x.Session == session })
		if i < 0 {
			t.Fatalf("%s is not listed: %+v", session, terms)
		}
		got, ok := turns.AgentOf(agents, turn.Session{ID: session, WorkspaceID: wt}, terms[i])
		if !ok || got.State != want {
			t.Errorf("the agent of %s = %+v, %v; want %s", session, got, ok, want)
		}
	}

	if ok, err := sessions.Type(ctx, "s-one", "hello"); err != nil || !ok {
		t.Fatalf("typed into a chat: %v, %v", ok, err)
	}
	var sent []string
	rt.Update(func(w *orcatest.World) { sent = slices.Clone(w.Sent) })
	if !slices.Equal(sent, []string{one + " hello"}) {
		t.Errorf("sent %q", sent)
	}

	if err := sessions.Close(ctx, "s-two"); err != nil {
		t.Fatal(err)
	}
	c, err := sessions.Census(ctx)
	if err != nil || !c.CompleteOf("orca") {
		t.Fatalf("census %+v, %v", c, err)
	}
	if _, gone := c.Sessions["s-two"]; gone || c.Sessions["s-one"] != wt || c.Sessions["s-a"] != wt {
		t.Errorf("census sessions = %v, want the closed chat out", c.Sessions)
	}
}

func TestAChatDoesNotSayTheAppShowsATerminal(t *testing.T) {
	rt := orcatest.Start(t, orcatest.World{
		Worktrees: []orcatest.Worktree{{ID: "w", Agents: []orcatest.Agent{{Chat: "one", Kind: "claude", State: "done"}}}},
		Terminals: []orcatest.Terminal{{Handle: "term-a", WorktreeID: "w", TabID: "tab-a", Orphaned: true}},
	})
	c, err := orca.New(rt.Manager(), orca.Columns{}, nil).Census(context.Background())
	if err != nil || len(c.Handles) != 2 || c.Shown {
		t.Fatalf("census = %+v, %v; want both processes and no window known to show a terminal", c, err)
	}
}

func TestTheCensusSaysWhichChatsItMayLeaveOut(t *testing.T) {
	ctx := context.Background()
	gone := orcatest.ChatHandle("gone")
	for _, c := range []struct {
		name    string
		update  func(*orcatest.World)
		restart bool
		handle  string
		ws      string
		settled time.Duration
		want    bool
	}{
		{"a chat Orca no longer lists", nil, false, gone, "w", 2 * time.Minute, false},
		{"an Orca seen less than two minutes ago", nil, false, gone, "w", 2*time.Minute - time.Nanosecond, true},
		{"a truncated listing", func(w *orcatest.World) { w.Truncated = true }, false, gone, "w", 2 * time.Minute, true},
		{"an omitted host", func(w *orcatest.World) { w.OmittedHosts = []string{"ssh:box"} }, false, gone, "w", 2 * time.Minute, true},
		{"a hidden workspace", nil, false, gone, "hidden", 2 * time.Minute, true},
		{"a removed workspace", nil, false, gone, "removed", 2 * time.Minute, false},
		{"a chat with no workspace", nil, false, gone, "", 2 * time.Minute, false},
		{"another Orca", nil, true, gone, "w", 2 * time.Minute, true},
		{"a terminal", nil, true, "term-gone", "w", 2 * time.Minute, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			rt := orcatest.Start(t, orcatest.World{Worktrees: []orcatest.Worktree{{ID: "w"}, {ID: "hidden", Hidden: true}}})
			now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
			cache := workspace.NewCache(rt.Manager(), nil, func() time.Time { return now })
			a := orca.NewAdapter(rt.Manager(), cache)
			census := func() turns.ProcessCensus {
				t.Helper()
				if _, err := cache.Read(ctx, wsdomain.PartWorkspaces); err != nil {
					t.Fatal(err)
				}
				got, err := a.Census(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			census()
			now = now.Add(c.settled)
			if c.update != nil {
				rt.Update(c.update)
			}
			if c.restart {
				if err := rt.Restart("other"); err != nil {
					t.Fatal(err)
				}
			}
			if got := census().MayRun(c.handle, c.ws); got != c.want {
				t.Fatalf("MayRun = %v, want %v", got, c.want)
			}
		})
	}
}

func TestTheCensusReadsNoWorkspacesAndCountsAnUnknownOneAsHidden(t *testing.T) {
	rt := orcatest.Start(t, orcatest.World{Worktrees: []orcatest.Worktree{{ID: "w"}}})
	now := time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)
	a := orca.NewAdapter(rt.Manager(), workspace.NewCache(rt.Manager(), nil, func() time.Time { return now }))
	if _, err := a.Census(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	c, err := a.Census(context.Background())
	if err != nil || !c.MayRun(orcatest.ChatHandle("one"), "elsewhere") || c.MayRun(orcatest.ChatHandle("one"), "w") {
		t.Fatalf("census %+v, %v", c, err)
	}
}
