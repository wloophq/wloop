package mcp

import (
	"context"
	"net/http"
	"testing"

	"github.com/wloophq/wloop/internal/api"
	psource "github.com/wloophq/wloop/internal/plugins/source"
)

// adoptingTurns knows no handle until a manager's handle is resolved.
type adoptingTurns struct {
	fakeTurns
	known map[string]string
}

func (f *adoptingTurns) SessionOfHandle(_ context.Context, handle string) (string, bool, error) {
	id, ok := f.known[handle]
	return id, ok, nil
}

func (f *adoptingTurns) Resolve(_ context.Context, manager, handle string) (string, error) {
	id := "s-" + manager + "-" + handle
	f.known[handle] = id
	return id, nil
}

func TestAToolCallAdoptsTheSessionOfAManagersHandle(t *testing.T) {
	for name, c := range map[string]struct {
		manager string
		want    string
	}{
		"an enabled manager": {"desktop", "s-desktop-local_1"},
		"a disabled manager": {"orca", ""},
		"no manager":         {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakePlugin{answer: psource.Answer{Name: "drafted", Fields: map[string]any{"ID": 1, "Rev": 1, "Unit": "", "Where": "", "Link": ""}}}
			s := &Server{Turns: &adoptingTurns{known: map[string]string{}}, Port: 47800, Texts: bundledTexts,
				Managers: []string{"desktop"}, Plugins: []PluginTool{f.tool(t, "slack_post")}}
			withManager := func(r *http.Request) {
				if c.manager != "" {
					r.Header.Set(api.ManagerHeader, c.manager)
				}
			}
			sid := call(t, s, "", "local_1", initialize, withManager).Header().Get("Mcp-Session-Id")
			call(t, s, sid, "local_1", toolCallBody("slack_post", `{"target":"#releases","text":"hi"}`), withManager)
			if len(f.calls) != 1 || f.calls[0].session != c.want {
				t.Fatalf("calls %+v, want session %q", f.calls, c.want)
			}
		})
	}
}
