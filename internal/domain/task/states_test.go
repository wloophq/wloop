package task_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// bundled are the bundled profile's states, in its order.
type bundledStates struct{}

var bundled = bundledStates{}

var bundledTable = []struct {
	name string
	c    task.Category
}{
	{"inbox", task.CategoryInbox}, {"next", task.CategoryReady}, {"waiting", task.CategoryReady},
	{"scheduled", task.CategoryDeferred}, {"someday", task.CategoryDeferred}, {"done", task.CategoryDone},
	{"reference", task.CategoryDone}, {"trash", task.CategoryDropped},
}

func (bundledStates) CategoryOf(s string) (task.Category, bool) {
	for _, r := range bundledTable {
		if r.name == s {
			return r.c, true
		}
	}
	return "", false
}

func (bundledStates) FirstOf(c task.Category) string {
	for _, r := range bundledTable {
		if r.c == c {
			return r.name
		}
	}
	return ""
}

// PropOf is the bundled property each role acts on.
func (bundledStates) PropOf(r task.Role) (string, []string) {
	switch r {
	case task.RoleArea:
		return "area", nil
	case task.RoleContexts:
		return "contexts", nil
	case task.RoleStar:
		return "focus", []string{"on", "off"}
	case task.RoleDeadline:
		return "due", nil
	case task.RoleMerged:
		return "merged", nil
	}
	return "", nil
}

// Opens is the bundled opens.expr.
func (bundledStates) Opens(f task.ItemFacts) (bool, error) {
	return f.UnitProvider != "slack" && (f.Held && f.Waits && !f.UnitKey ||
		(f.Waits || f.UnitKey) && (f.RequestedByMe || f.AssignedToMe || f.UnitFollowed)), nil
}

// Ready is the bundled opens.ready.
func (bundledStates) Ready(f task.ItemFacts) (bool, error) {
	return f.UnitProvider == "slack" && f.SelfAssigned && f.Kind != "decision", nil
}

// UnitTask is the bundled unit_task.providers.
func (bundledStates) UnitTask(p unit.ProviderID) bool { return p == "slack" }

// ReopensDropped is the bundled unit_task.reopen_dropped.
func (bundledStates) ReopensDropped(p unit.ProviderID) bool { return p == "slack" }

// AsksTitle is the bundled derived.title.
func (bundledStates) AsksTitle(first string, more int) (string, error) {
	if more == 0 {
		return first, nil
	}
	return fmt.Sprintf("%s (+%d more)", first, more), nil
}

func must[T any](t *testing.T, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func reconciled(t *testing.T, f task.UnitFacts, its []items.Item, me task.Me, have []task.Task, st task.Rules, now time.Time) []task.Change {
	t.Helper()
	cs, err := task.Reconcile(f, its, me, have, st, now)
	return must(t, cs, err)
}
