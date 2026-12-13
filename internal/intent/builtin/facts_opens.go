package builtin

import (
	"github.com/wloophq/wloop/internal/domain/task"
	"github.com/wloophq/wloop/internal/intent/expr"
)

// OpensSlot holds the facts tasks.toml's opens.expr and opens.ready read: an open item on the unit whose items
// are reconciled, that does not wait on you for opens.expr and that does for opens.ready.
const OpensSlot FactSlot = "opens"

var opn = []FactSlot{OpensSlot}

var opensFacts = []Fact{
	fact("item.unit_provider", expr.String, opn, "The provider of the item's unit, such as github or slack."),
	fact("item.unit_followed", expr.Bool, opn, "You care about the item's unit: a pull request in scope, adopted or tracked, a Slack thread you follow or a 1:1 DM with a person."),
	fact("item.kind", expr.String, opn, "The item's kind: request, question, decision or todo."),
	fact("item.waits", expr.Bool, opn, "The item waits on someone other than you."),
	fact("item.self_assigned", expr.Bool, opn, "You took the item on yourself: you are its assignee by basis self_assigned, as the Slack extractor records a commitment you wrote or an ask you accepted."),
	fact("item.unit_key", expr.Bool, opn, "The item's task key names its unit, as a plugin keys the unit's own task, such as a pull request's."),
	fact("item.requested_by_me", expr.Bool, opn, "You requested the item."),
	fact("item.assigned_to_me", expr.Bool, opn, "You are an assignee of the item while no other assignee is someone it waits on."),
	fact("item.held", expr.Bool, opn, "An open task holds the item."),
}

// OpensFacts are f as the facts of OpensSlot, by name.
func OpensFacts(f task.ItemFacts) map[string]any {
	return map[string]any{
		"item.unit_provider": string(f.UnitProvider), "item.unit_followed": f.UnitFollowed, "item.kind": string(f.Kind),
		"item.waits": f.Waits, "item.self_assigned": f.SelfAssigned, "item.unit_key": f.UnitKey,
		"item.requested_by_me": f.RequestedByMe, "item.assigned_to_me": f.AssignedToMe, "item.held": f.Held,
	}
}
