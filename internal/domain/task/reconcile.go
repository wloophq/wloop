package task

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/unit"
)

const itemOpen items.State = "open"

// Reconcile is what the items of one unit call for, given the tasks that hold them or the unit.
//
// One task per task key (items.Item.TaskKey, else the item id) of the open items that call for a task: each
// that waits on Me, and each other that st.Opens says calls for one over its ItemFacts, which is also what
// keeps an open task holding it. An item its plugin keys on nothing takes f.Unit's own key when st.UnitTask
// says so of the unit's provider (Keyed), so every ask of the unit is one task. An item a task already holds
// stays with that task, so a task the user merged keeps its items. Every item of a key goes to one task holding
// one of them: for a st.UnitTask provider, an open one first, of those one the user shaped (out of the inbox,
// snoozed or merged), then the oldest, and of closed ones the one updated last, and another task loses those
// items and resolves once it holds nothing more, naming in Change.Into the task that took them, but a task the
// user dropped, merged or made a project keeps the items it holds; for any other provider, the first task
// holding one, an open one first. A key no task holds that names f.Unit goes to the unit's own task (UnitTask)
// while it is open, else to the oldest open task holding f.Unit as a link, such as a task you started whose
// pull request was attached, else to its own closed one; any other gets a new task, DerivedID of the key, in
// the first state of the category its first item starts in, or, for a st.UnitTask provider, the inbox when one
// of its items does. An item starts in the category it proposes (items.Item.Initial), else, waiting on Me, in
// the inbox unless st.Ready says it is ready, and any other in the ready category. A new task takes the item's
// contexts and deadline in the properties of RoleContexts and RoleDeadline, and the kind f.Kind names, as the
// plugin writes them. A derived task holding the items of one key of f.Unit alone and no other unit is titled
// st.AsksTitle over its oldest ask for a st.UnitTask provider; for any other, one holding one item, merged with
// none, takes its summary.
//
// A derived task none of whose items calls for it any more is resolved into the done category, saying whether
// its items resolved or an open one no longer calls for it. The task of a key that names f.Unit, the unit's
// one task, while it holds no other unit, is resolved only when an item of its key resolved after the task
// last opened or closed (OpenChanged), so one the user opened again stays open until the unit moves, or, when
// the key is st.UnitTask's, when an ask it held no longer calls for it. When the plugin keys the unit's items
// on the unit, the task is dropped once its card says the user no longer Cares about the unit
// (PropUnfollowed), to come back when they do again. A task that was clarified never returns to the inbox: a
// done task moves back into the ready category with Changed set only when its unit asks something new of Me,
// an item waiting on Me that the task did not hold or that asked again after the task last closed, or when an
// item the task held as resolved opens again after that; an item that opens again on an open task sets
// Changed and keeps its state. The unit's own task of a st.UnitTask provider comes back instead, Changed, into
// the category those asks start in, the inbox unless st.Ready says each is ready, from done, from deferred
// while it holds no wake, and from dropped when st.ReopensDropped says so of its provider, on an ask of Me it
// does not hold open: a new one, or one it held that stopped waiting on Me and asks again. A task in the inbox
// all of whose items are ready moves into the ready category, Changed. Any other task the user dropped stays
// dropped.
//
// Never changes the state, the parent or a property the user set, except to resolve, reopen and move as said.
//
// Due: items.Item.Deadline in RFC 3339 is taken as is; "YYYY-MM-DD" is that day's midnight in now's location,
// overdue once the day ends (OverdueFrom); anything else is none. Of several, the one overdue first.
func Reconcile(f UnitFacts, its []items.Item, me Me, have []Task, st Rules, now time.Time) ([]Change, error) {
	ownKey := f.Unit.String()
	unitTask := st.UnitTask(f.Unit.Provider)
	pluginKeyed := slices.ContainsFunc(its, func(it items.Item) bool { return it.TaskKey == ownKey })
	its = Keyed(f.Unit, its, st)
	grouped := !pluginKeyed && slices.ContainsFunc(its, func(it items.Item) bool { return it.TaskKey == ownKey })
	byID := map[ID]Task{}
	holder := map[ItemRef]ID{}
	var order []ID
	for _, e := range have {
		if _, dup := byID[e.ID]; dup {
			continue
		}
		byID[e.ID], order = e, append(order, e.ID)
		for _, r := range slices.Concat(e.Items, e.Resolved) {
			if old, ok := holder[r]; !ok || !byID[old].Open() && e.Open() {
				holder[r] = e.ID
			}
		}
	}
	keyed := keyHolders(f, its, holder, byID, order, unitTask, st)
	wanted := map[ID][]items.Item{}
	initials := map[ID]Category{}
	ready := map[ItemRef]bool{}
	var created []ID
	var out []Change
	for _, it := range its {
		id, held := holder[refOf(f, it)]
		initial, ok, isReady, err := calls(f, it, me, held && byID[id].Open(), it.TaskKey == ownKey && !grouped, st)
		if err != nil {
			return nil, err
		}
		ready[refOf(f, it)] = isReady
		if it.TaskKey != "" && !(held && unitTask && keepsItems(byID[id], st)) {
			id, held = keyed[it.TaskKey]
		}
		if !ok {
			continue
		}
		if !held {
			id = DerivedID(f.Unit, keyOf(it))
			if into, ok := mergedInto(id, byID, order, st); ok {
				id = into
			}
		}
		if _, known := byID[id]; !known {
			if len(wanted[id]) == 0 {
				created = append(created, id)
				initials[id] = initial
			} else if unitTask && initial == CategoryInbox {
				initials[id] = initial
			}
		}
		wanted[id] = append(wanted[id], it)
	}
	for _, id := range created {
		e, err := newTask(id, f, wanted[id], initials[id], st, now)
		if err != nil {
			return nil, err
		}
		out = append(out, Change{Op: OpCreate, Task: e, Why: "derived from " + f.Unit.String()})
	}
	claimed := map[ItemRef]ID{}
	for id, ws := range wanted {
		for _, it := range ws {
			claimed[refOf(f, it)] = id
		}
	}
	own, hasOwn := keyed[ownKey]
	for _, id := range order {
		old := byID[id]
		kept, movedTo := old, ID("")
		if unitTask {
			kept, movedTo = yielded(old, claimed)
		}
		e, op, why := kept, OpUpdate, ""
		var err error
		switch ws, ok := wanted[id]; {
		case ok:
			e, why, err = update(kept, f, ws, ready, me, st, now)
		case hasOwn && id == own && !(unitTask && old.Origin == OriginGate):
			e.Items, e.Resolved = unheld(kept, f.Unit)
			why = "no item calls for it"
			alone := len(old.Units) == 1
			if merged(old, st) {
				alone = len(e.Items) == 0
			}
			switch {
			case !old.Open() || old.Origin != OriginDerived:
			case !grouped && f.Carded && !f.Cares && (!merged(old, st) || len(e.Items) == 0):
				op, why = OpResolve, "its unit is no longer followed"
				err = e.MoveTo(CategoryDropped, st)
				e.SetProp(PropUnfollowed, Value{Time: now}, WriterPlugin, now)
			case alone && grouped && (holdsOf(kept, f.Unit) || settledSince(its, ownKey, old.openChangedAt())):
				op, why = OpResolve, resolvedWhy(old, f, its)
				err = e.MoveTo(CategoryDone, st)
			case alone && settledSince(its, ownKey, old.openChangedAt()):
				op, why = OpResolve, "its unit asks nothing more"
				err = e.MoveTo(CategoryDone, st)
			}
		case (old.Origin == OriginDerived || old.Origin == OriginGate) && slices.Contains(old.Units, f.Unit) && merged(old, st):
			e.Items, e.Resolved = unheld(kept, f.Unit)
			why = "no item of " + f.Unit.String() + " calls for it"
			if old.Open() && len(e.Items) == 0 && len(old.Items)+len(old.Resolved) > 0 {
				op, why = OpResolve, cmp.Or(movedWhy(movedTo), resolvedWhy(old, f, its))
				err = e.MoveTo(CategoryDone, st)
			}
		case old.Origin == OriginDerived && slices.Contains(old.Units, f.Unit) && len(old.Items)+len(old.Resolved) > 0:
			e.Items, e.Resolved, why = nil, settle(kept.Resolved, kept.Items...), "no item calls for it"
			if old.Open() {
				op, why = OpResolve, cmp.Or(movedWhy(movedTo), resolvedWhy(old, f, its))
				err = e.MoveTo(CategoryDone, st)
			}
		}
		if err != nil {
			return nil, err
		}
		if !e.Same(old) {
			e.Updated = now
			c := Change{Op: op, Task: e, Why: why}
			if op == OpResolve && len(e.Items) == 0 {
				c.Into = movedTo
			}
			out = append(out, c)
		}
	}
	return out, nil
}

// Keyed is its with each item its plugin keys on nothing keyed on u, the key of u's own task, when st.UnitTask
// says the items of u's provider are asks of their unit's one task; its as it is otherwise.
func Keyed(u unit.Unit, its []items.Item, st Rules) []items.Item {
	if !st.UnitTask(u.Provider) || !slices.ContainsFunc(its, func(it items.Item) bool { return it.TaskKey == "" }) {
		return its
	}
	out := slices.Clone(its)
	for i := range out {
		if out[i].TaskKey == "" {
			out[i].TaskKey = u.String()
		}
	}
	return out
}

// droppedByUser says whether the user dropped e.
func droppedByUser(e Task) bool {
	return e.Category == CategoryDropped && e.Prop(PropUnfollowed).Time.IsZero()
}

// keepsItems says whether e keeps the items it holds when another task takes their key: one the user dropped,
// merged or made a project.
func keepsItems(e Task, st Profile) bool { return droppedByUser(e) || merged(e, st) || e.IsProject() }

// yielded is old without the refs another task takes now (claimed), and that task; "" when it gives none.
func yielded(old Task, claimed map[ItemRef]ID) (Task, ID) {
	var to ID
	gone := func(r ItemRef) bool {
		id, ok := claimed[r]
		if ok && id != old.ID {
			to = cmp.Or(to, id)
			return true
		}
		return false
	}
	kept := old
	kept.Items = slices.DeleteFunc(slices.Clone(old.Items), gone)
	kept.Resolved = slices.DeleteFunc(slices.Clone(old.Resolved), gone)
	return kept, to
}

func movedWhy(to ID) string {
	if to == "" {
		return ""
	}
	return "its items moved to " + string(to)
}

// holdsOf says whether e holds an item of u.
func holdsOf(e Task, u unit.Unit) bool {
	return slices.ContainsFunc(e.Items, func(r ItemRef) bool { return r.Unit == u })
}

func keyOf(it items.Item) string { return cmp.Or(it.TaskKey, it.ID) }

// keyHolders is the task of each task key the items its set: the task holding one of the key's items, of those
// the one takesKey puts first when unitTask says f.Unit's items are asks of its one task, else an open one first,
// then the first holder; else, for the key that names f.Unit, the unit's own open task (UnitTask), else the
// oldest open task that holds f.Unit as a link, else its own closed one.
func keyHolders(f UnitFacts, its []items.Item, holder map[ItemRef]ID, byID map[ID]Task, order []ID, unitTask bool, st Profile) map[string]ID {
	out := map[string]ID{}
	if unitTask {
		out = rankedHolders(f, its, byID, order, st)
	} else {
		for _, it := range its {
			id, ok := holder[refOf(f, it)]
			if it.TaskKey == "" || !ok {
				continue
			}
			if cur, has := out[it.TaskKey]; !has || !byID[cur].Open() && byID[id].Open() {
				out[it.TaskKey] = id
			}
		}
	}
	own := f.Unit.String()
	if _, ok := out[own]; ok || !slices.ContainsFunc(its, func(it items.Item) bool { return it.TaskKey == own }) {
		return out
	}
	ts := make([]Task, 0, len(order))
	for _, id := range order {
		ts = append(ts, byID[id])
	}
	e, ok := UnitTask(ts, f.Unit)
	if l, linked := linking(ts, f.Unit); linked && (!ok || !e.Open()) {
		e, ok = l, true
	}
	if ok {
		out[own] = e.ID
	}
	return out
}

// rankedHolders is the task of each task key the items its set that takesKey puts first of those holding one of
// the key's items.
func rankedHolders(f UnitFacts, its []items.Item, byID map[ID]Task, order []ID, st Profile) map[string]ID {
	refs := map[string][]ItemRef{}
	for _, it := range its {
		if it.TaskKey != "" {
			refs[it.TaskKey] = append(refs[it.TaskKey], refOf(f, it))
		}
	}
	out := map[string]ID{}
	for key, rs := range refs {
		var best *Task
		for _, id := range order {
			e := byID[id]
			holds := func(r ItemRef) bool { return slices.Contains(e.Items, r) || slices.Contains(e.Resolved, r) }
			if slices.ContainsFunc(rs, holds) && (best == nil || takesKey(e, *best, st)) {
				best = &e
			}
		}
		if best != nil {
			out[key] = best.ID
		}
	}
	return out
}

// takesKey says whether e takes the items of a key before than, both holding one of them: an open task first;
// of open ones, one the user shaped (moved out of the inbox, snoozed or merged), since folding into it keeps
// what they decided, then the oldest; of closed ones, the one updated last; then by id.
func takesKey(e, than Task, st Profile) bool {
	if e.Open() != than.Open() {
		return e.Open()
	}
	if !e.Open() {
		return cmp.Or(than.Updated.Compare(e.Updated), strings.Compare(string(e.ID), string(than.ID))) < 0
	}
	shaped := func(t Task) bool { return t.Category != CategoryInbox || t.Asleep || merged(t, st) }
	return cmp.Or(compareBool(shaped(than), shaped(e)), e.Created.Compare(than.Created), strings.Compare(string(e.ID), string(than.ID))) < 0
}

// linking is the oldest open task that holds u after its first unit, such as a task you started that its pull
// request was attached to.
func linking(ts []Task, u unit.Unit) (Task, bool) {
	var first *Task
	for i, e := range ts {
		if !e.Open() || len(e.Units) < 2 || !slices.Contains(e.Units[1:], u) {
			continue
		}
		if first == nil || cmp.Or(e.Created.Compare(first.Created), strings.Compare(string(e.ID), string(first.ID))) < 0 {
			first = &ts[i]
		}
	}
	if first == nil {
		return Task{}, false
	}
	return *first, true
}

// UnitTask is u's own task among ts, whatever its state: of the tasks whose first unit is u, an open one
// first, the one holding an item of u, then the oldest, then by id; with none open, the one updated last.
func UnitTask(ts []Task, u unit.Unit) (Task, bool) {
	holds := func(e Task) bool { return slices.ContainsFunc(e.Items, func(r ItemRef) bool { return r.Unit == u }) }
	better := func(e, than Task) bool {
		if e.Open() != than.Open() {
			return e.Open()
		}
		if !e.Open() {
			return cmp.Or(than.Updated.Compare(e.Updated), strings.Compare(string(e.ID), string(than.ID))) < 0
		}
		return cmp.Or(compareBool(holds(than), holds(e)), e.Created.Compare(than.Created), strings.Compare(string(e.ID), string(than.ID))) < 0
	}
	var first *Task
	for i, e := range ts {
		if len(e.Units) == 0 || e.Units[0] != u {
			continue
		}
		if first == nil || better(e, *first) {
			first = &ts[i]
		}
	}
	if first == nil {
		return Task{}, false
	}
	return *first, true
}

// compareBool is -1 when only b holds, 1 when only a does.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// merged says whether e lists a task merged into it, in the property of role merged.
func merged(e Task, st Profile) bool { return len(e.Role(st, RoleMerged).List) > 0 }

// mergedInto is the task of have that lists id as merged into it, whatever its state.
func mergedInto(id ID, byID map[ID]Task, order []ID, st Profile) (ID, bool) {
	for _, h := range order {
		if slices.Contains(byID[h].Role(st, RoleMerged).List, string(id)) {
			return h, true
		}
	}
	return "", false
}

// unheld is what old holds once no item of u calls for it: those items move to its resolved ones.
func unheld(old Task, u unit.Unit) (held, resolved []ItemRef) {
	here := slices.DeleteFunc(slices.Clone(old.Items), func(r ItemRef) bool { return r.Unit != u })
	held = slices.DeleteFunc(slices.Clone(old.Items), func(r ItemRef) bool { return r.Unit == u })
	if len(held) == 0 {
		held = nil
	}
	return held, settle(old.Resolved, here...)
}

// calls says whether item it calls for a task, the category a new task of it starts in, and whether it is
// ready: an open item that waits on Me calls for one, in the inbox, or in the ready category and ready when
// st.Ready says so of it; any other open item calls for one, in the ready category, when st.Opens says so of
// it. A category its plugin proposes (items.Item.Initial) wins over both. held says that an open task holds
// it, unitKey that its plugin keys it on f.Unit.
func calls(f UnitFacts, it items.Item, me Me, held, unitKey bool, st Rules) (start Category, ok, ready bool, err error) {
	if it.State != itemOpen {
		return "", false, false, nil
	}
	facts := ItemFacts{UnitProvider: f.Unit.Provider, UnitFollowed: f.Cares, Kind: it.Kind,
		Waits:        slices.ContainsFunc(it.WaitingOn, func(p items.Person) bool { return !isMe(p, me) }),
		SelfAssigned: it.Basis == items.SelfAssigned && slices.ContainsFunc(it.Assignees, func(p items.Person) bool { return isMe(p, me) }),
		UnitKey:      unitKey, RequestedByMe: isMe(it.Requester, me), AssignedToMe: assignedToMe(it, me), Held: held}
	start, ok = CategoryReady, true
	if waitsOnMe(it, me) {
		start = CategoryInbox
		if ready, err = st.Ready(facts); err != nil {
			return "", false, false, err
		}
		if ready {
			start = CategoryReady
		}
	} else if ok, err = st.Opens(facts); err != nil {
		return "", false, false, err
	}
	if it.Initial != "" {
		start = Category(it.Initial)
	}
	return start, ok, ready, nil
}

// resolvedWhy is why old, none of whose items of f.Unit calls for it any more, resolves.
func resolvedWhy(old Task, f UnitFacts, its []items.Item) string {
	if slices.ContainsFunc(its, func(it items.Item) bool { return it.State == itemOpen && slices.Contains(old.Items, refOf(f, it)) }) {
		return "no item calls for it"
	}
	return "its items resolved"
}

// assignedToMe says whether Me is assigned it while no other assignee is what it waits on.
func assignedToMe(it items.Item, me Me) bool {
	assigned := func(p items.Person) bool {
		them := items.Identity{Keys: []string{p.Key}, Codecs: me.Codecs}
		return slices.ContainsFunc(it.Assignees, func(a items.Person) bool { return a.Is(them) })
	}
	return slices.ContainsFunc(it.Assignees, func(p items.Person) bool { return isMe(p, me) }) &&
		!slices.ContainsFunc(it.WaitingOn, func(p items.Person) bool { return !isMe(p, me) && assigned(p) })
}

func newTask(id ID, f UnitFacts, ws []items.Item, initial Category, st Rules, now time.Time) (Task, error) {
	title := ws[0].Summary
	if st.UnitTask(f.Unit.Provider) {
		title = asksTitle(ws, st)
	}
	e := Task{ID: id, Title: title, Origin: OriginDerived, Created: now, Updated: now}
	for _, it := range ws {
		e.Items = append(e.Items, refOf(f, it))
		e.Units = mergeUnits(e.Units, unitsOf(f, it))
	}
	sortRefs(e.Items)
	if err := e.MoveTo(initial, st); err != nil {
		return e, err
	}
	e.SetRole(st, RoleDeadline, Value{Time: deadline(ws, now.Location())}, WriterPlugin, now)
	e.SetRole(st, RoleContexts, Value{List: slices.Clone(ws[0].Contexts)}, WriterPlugin, now)
	e.SetProp(PropKind, Value{Text: f.Kind}, WriterPlugin, now)
	return e, nil
}

// update refreshes what the items ws own of old, which holds them or is their derived task, and keeps what
// the user set: old holds of f.Unit's items exactly ws, and keeps the others it held as Resolved. A task a gate
// opened on the unit before its items came becomes the derived task of the unit's key, and a unit's own task
// reconcile dropped once nobody followed the unit comes back into the ready category, Changed, when it is
// followed again. An item old does not hold opened again marks an open task Changed. A new ask, an item waiting
// on me that old did not hold or that asked again after old closed, moves a done task back into the ready
// category, Changed, as does an item it held as resolved that opened again after that. The unit's own task of a
// st.UnitTask provider comes back instead into the category those items start in, the ready one when ready says
// each is, else the inbox, from done, from deferred while it holds no wake, and, when st.ReopensDropped says so
// of the provider, from dropped on an ask of me it did not hold open. A task in the inbox that holds ws alone,
// all of them ready, moves into the ready category, Changed.
func update(old Task, f UnitFacts, ws []items.Item, ready map[ItemRef]bool, me Me, st Rules, now time.Time) (Task, string, error) {
	unitTask := st.UnitTask(f.Unit.Provider)
	e := old
	e.Items = slices.DeleteFunc(slices.Clone(old.Items), func(r ItemRef) bool { return r.Unit == f.Unit })
	reopened, asks, newAsk, back, own := false, false, false, false, false
	allReady, backReady := true, true
	closed := old.openChangedAt()
	var calling []ItemRef
	for _, it := range ws {
		r := refOf(f, it)
		calling = append(calling, r)
		fresh := !slices.Contains(old.Items, r)
		asking := waitsOnMe(it, me) && (fresh || askedAt(it).After(closed))
		returning := slices.Contains(old.Resolved, r) && it.UpdatedAt.After(closed)
		reopened = reopened || fresh
		asks = asks || asking
		newAsk = newAsk || waitsOnMe(it, me) && fresh
		back = back || returning
		allReady = allReady && ready[r]
		if asking || returning {
			backReady = backReady && ready[r]
		}
		own = own || it.TaskKey == f.Unit.String()
		if !slices.Contains(e.Items, r) {
			e.Items = append(e.Items, r)
		}
		e.Units = mergeUnits(e.Units, unitsOf(f, it))
	}
	here := slices.DeleteFunc(slices.Clone(old.Items), func(r ItemRef) bool { return r.Unit != f.Unit })
	e.Resolved = settle(slices.DeleteFunc(settle(old.Resolved, here...), func(r ItemRef) bool { return slices.Contains(calling, r) }))
	sortRefs(e.Items)
	if old.Origin == OriginGate && slices.ContainsFunc(ws, func(it items.Item) bool { return it.TaskKey != "" }) {
		e.Origin = OriginDerived
	}
	switch {
	case e.Origin != OriginDerived:
	case unitTask && len(e.Items) == len(ws) && oneKey(ws) && slices.Equal(e.Units, []unit.Unit{f.Unit}):
		e.Title = asksTitle(ws, st)
	case !unitTask && len(e.Items) == 1 && !merged(old, st):
		e.Title = ws[0].Summary
	}
	if due, _ := st.PropOf(RoleDeadline); due != "" && e.Written[due].By != WriterPerson {
		e.SetProp(due, Value{Time: deadline(ws, now.Location())}, WriterPlugin, now)
	}
	refollowed := old.Category == CategoryDropped && !old.Prop(PropUnfollowed).Time.IsZero() && f.Cares
	if refollowed {
		e.SetProp(PropUnfollowed, Value{}, WriterPlugin, now)
		if err := e.MoveTo(CategoryReady, st); err != nil {
			return e, "", err
		}
		e.Changed = true
		return e, "its unit is followed again", nil
	}
	comeback := CategoryReady
	if unitTask && own && !backReady {
		comeback = CategoryInbox
	}
	why, to := "items changed", Category("")
	switch {
	case old.Category == CategoryDone && (asks || back):
		to, why = comeback, "an item reopened"
	case unitTask && own && old.Category == CategoryDeferred && !old.Asleep && (asks || back):
		to, why = comeback, "its unit asks something new of you"
	case droppedByUser(old) && newAsk && own && st.ReopensDropped(f.Unit.Provider):
		to, why = comeback, "its unit asks something new of you"
	case reopened && old.Open():
		e.Changed, why = true, "an item reopened"
	}
	if to != "" {
		if err := e.MoveTo(to, st); err != nil {
			return e, "", err
		}
		e.Changed = true
	}
	if e.Category == CategoryInbox && allReady && len(e.Items) == len(ws) {
		if err := e.MoveTo(CategoryReady, st); err != nil {
			return e, "", err
		}
		e.Changed, why = true, "you took on what it asks"
	}
	return e, why, nil
}

// Comeback is the category e, f.Unit's own task, comes back into when something new reaches the user on the
// unit, such as a gate, while they dropped it, given its items its: the ready category when st.Ready says each
// open item e holds that waits on Me is ready, else the inbox; false when e stays dropped, as it does but for a
// task the user dropped of a provider st.ReopensDropped names.
func Comeback(f UnitFacts, its []items.Item, e Task, me Me, st Rules) (Category, bool, error) {
	if !droppedByUser(e) || !st.ReopensDropped(f.Unit.Provider) {
		return "", false, nil
	}
	asks := 0
	for _, it := range its {
		if !slices.Contains(e.Items, refOf(f, it)) || !waitsOnMe(it, me) {
			continue
		}
		_, ok, ready, err := calls(f, it, me, false, false, st)
		if err != nil {
			return "", false, err
		}
		if ok && !ready {
			return CategoryInbox, true, nil
		}
		asks++
	}
	if asks == 0 {
		return CategoryInbox, true, nil
	}
	return CategoryReady, true, nil
}

// oneKey says whether every item of ws has the same task key.
func oneKey(ws []items.Item) bool {
	return !slices.ContainsFunc(ws, func(it items.Item) bool { return keyOf(it) != keyOf(ws[0]) })
}

// asksTitle is st.AsksTitle over the oldest of ws and how many others there are.
func asksTitle(ws []items.Item, st Rules) string {
	first := slices.MinFunc(ws, func(a, b items.Item) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return st.AsksTitle(first.Summary, len(ws)-1)
}

// openChangedAt is when e last opened or closed, its last write when the store has no such time for it, as a
// release before the time was kept leaves it.
func (e Task) openChangedAt() time.Time {
	if e.OpenChanged.IsZero() {
		return e.Updated
	}
	return e.OpenChanged
}

// askedAt is when item it made its ask: its origin's time, which a reworded summary or an added evidence leaves
// alone, else its last change.
func askedAt(it items.Item) time.Time {
	if it.Origin.At.IsZero() {
		return it.UpdatedAt
	}
	return it.Origin.At
}

// settledSince says whether an item of task key key resolved after at, such as after its task last opened.
func settledSince(its []items.Item, key string, at time.Time) bool {
	return slices.ContainsFunc(its, func(it items.Item) bool {
		return it.TaskKey == key && it.State != itemOpen && it.UpdatedAt.After(at)
	})
}

func waitsOnMe(it items.Item, me Me) bool {
	return slices.ContainsFunc(it.WaitingOn, func(p items.Person) bool { return isMe(p, me) })
}

func refOf(f UnitFacts, it items.Item) ItemRef {
	u := it.Unit
	if u.IsZero() {
		u = f.Unit
	}
	return ItemRef{Unit: u, Item: it.ID}
}

// deadline is the due of its's deadlines that turns overdue first.
func deadline(its []items.Item, loc *time.Location) time.Time {
	var d time.Time
	for _, it := range its {
		if t, ok := ParseDue(it.Deadline, loc); ok && (d.IsZero() || OverdueFrom(t, loc).Before(OverdueFrom(d, loc))) {
			d = t
		}
	}
	return d
}

func unitsOf(f UnitFacts, it items.Item) []unit.Unit {
	out := []unit.Unit{f.Unit}
	if !it.Unit.IsZero() && it.Unit != f.Unit {
		out = append(out, it.Unit)
	}
	return out
}

func mergeUnits(a, b []unit.Unit) []unit.Unit {
	out := slices.Clone(a)
	for _, u := range b {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// settle is resolved with refs added, each once and sorted.
func settle(resolved []ItemRef, refs ...ItemRef) []ItemRef {
	out := slices.Clone(resolved)
	for _, r := range refs {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	sortRefs(out)
	if len(out) == 0 {
		return nil
	}
	return out
}
