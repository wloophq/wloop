package intent

import (
	"context"
	"slices"
	"testing"

	"github.com/wloophq/wloop/internal/core/tasks/taskstest"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"
	dunit "github.com/wloophq/wloop/internal/domain/unit"
)

// TestBundledStatesMatchTheBundledProfile keeps the tests' taskstest.BundledStates the bundled tasks.toml.
func TestBundledStatesMatchTheBundledProfile(t *testing.T) {
	t.Parallel()
	d, problems := loadTasksWith(t, defaultTasks(t), "")
	if problems != "" {
		t.Fatal(problems)
	}
	fake := taskstest.BundledStates
	for _, s := range d.States {
		if c, ok := fake.CategoryOf(s.Name); !ok || c != s.Category {
			t.Errorf("state %s: the fake says %q %v, the profile %q", s.Name, c, ok, s.Category)
		}
	}
	if len(d.States) != 8 {
		t.Errorf("the profile declares %d states; update taskstest.BundledStates", len(d.States))
	}
	for _, f := range everyItemFacts() {
		got, err := fake.Opens(f)
		want, perr := d.Opens(f)
		if err != nil || perr != nil || got != want {
			t.Errorf("opens %+v: the fake %v (%v), the profile %v (%v)", f, got, err, want, perr)
		}
		got, err = fake.Ready(f)
		want, perr = d.Ready(f)
		if err != nil || perr != nil || got != want {
			t.Errorf("ready %+v: the fake %v (%v), the profile %v (%v)", f, got, err, want, perr)
		}
	}
	for _, p := range []dunit.ProviderID{dunit.GitHub, "slack", dunit.Task} {
		if fake.UnitTask(p) != d.UnitTask(p) {
			t.Errorf("unit_task of %s: the fake %v, the profile %v", p, fake.UnitTask(p), d.UnitTask(p))
		}
		if fake.ReopensDropped(p) != d.ReopensDropped(p) {
			t.Errorf("unit_task.reopen_dropped of %s: the fake %v, the profile %v", p, fake.ReopensDropped(p), d.ReopensDropped(p))
		}
	}
	for _, more := range []int{0, 1, 3} {
		got, err := fake.AsksTitle("answer it", more)
		want, perr := d.AsksTitle("answer it", more)
		if err != nil || perr != nil || got != want {
			t.Errorf("the title over %d more: the fake %q (%v), the profile %q (%v)", more, got, err, want, perr)
		}
	}
	for _, c := range task.Categories {
		if got, want := fake.FirstOf(c), d.FirstOf(c); got != want {
			t.Errorf("FirstOf(%s): the fake %q, the profile %q", c, got, want)
		}
	}
	for _, v := range d.VerbOrder {
		ff, ft, fok := fake.Move(string(v))
		pf, pt, pok := d.Move(string(v))
		if fok != pok || ft != pt || !slices.Equal(ff, pf) {
			t.Errorf("verb %s: the fake moves %v to %q (%v), the profile %v to %q (%v)", v, ff, ft, fok, pf, pt, pok)
		}
		if got, want := fake.Handler(string(v)), d.Handler(string(v)); got != want {
			t.Errorf("verb %s: the fake's handler %q, the profile's %q", v, got, want)
		}
		for _, a := range task.Actors {
			allow, _, _ := fake.Authority(context.Background(), string(v), a, task.Task{})
			if want := d.Verbs[string(v)].By[string(a)] == "true"; allow != want {
				t.Errorf("verb %s: the fake lets %s run it %v, the profile's by %q", v, a, allow, d.Verbs[string(v)].By[string(a)])
			}
		}
	}
}

// everyItemFacts are the item facts of every provider and kind the rules may name, in every combination of their
// flags.
func everyItemFacts() []task.ItemFacts {
	var out []task.ItemFacts
	for _, p := range []dunit.ProviderID{dunit.GitHub, "slack", dunit.Task} {
		for _, k := range []items.Kind{items.Request, items.Question, items.Decision, items.Todo} {
			for bits := range 1 << 7 {
				on := func(i int) bool { return bits&(1<<i) != 0 }
				out = append(out, task.ItemFacts{UnitProvider: p, UnitFollowed: on(0), Kind: k, Waits: on(1), SelfAssigned: on(6), UnitKey: on(2),
					RequestedByMe: on(3), AssignedToMe: on(4), Held: on(5)})
			}
		}
	}
	return out
}
