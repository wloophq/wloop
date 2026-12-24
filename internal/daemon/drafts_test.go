package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wloophq/wloop/internal/domain/gate"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/task"

	"github.com/wloophq/wloop/internal/api"
	"github.com/wloophq/wloop/internal/catalog"
	"github.com/wloophq/wloop/internal/core/gates"
	"github.com/wloophq/wloop/internal/core/outbox"
	"github.com/wloophq/wloop/internal/core/port"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/domain/draft"
	"github.com/wloophq/wloop/internal/domain/unit"
	intentload "github.com/wloophq/wloop/internal/intent"
	"github.com/wloophq/wloop/internal/intent/builtin"
	"github.com/wloophq/wloop/internal/keys"
	"github.com/wloophq/wloop/internal/plugins/bundled/bundledtest"
	"github.com/wloophq/wloop/internal/profile"
	"github.com/wloophq/wloop/internal/turn"
)

var slackUnit = unit.Unit{Provider: "slack", Key: "C000AAA 1700000000.000100"}

// fakeFx publishes into a list and verifies from found.
type fakeFx struct {
	mu     sync.Mutex
	calls  []string
	fail   error
	refuse error
	found  bool
	posted chan draft.ID
	// whereErr fails Where; whereHangs makes it wait for its deadline; wheres counts its calls.
	whereErr   error
	whereHangs bool
	wheres     int
}

func (f *fakeFx) Where(ctx context.Context, d draft.Draft) (string, error) {
	f.mu.Lock()
	f.wheres++
	hangs, err := f.whereHangs, f.whereErr
	f.mu.Unlock()
	if hangs {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	return "#general in the thread " + strconv.Quote(d.Unit.Key), nil
}

func (f *fakeFx) whereCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wheres
}

func (f *fakeFx) Publish(_ context.Context, d draft.Draft) (draft.Evidence, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("publish %d", d.ID))
	if f.posted != nil {
		f.posted <- d.ID
	}
	if f.fail != nil {
		return draft.Evidence{}, f.fail
	}
	return draft.Evidence{Ref: fmt.Sprint(d.ID), Permalink: fmt.Sprintf("https://example.test/p/%d", d.ID)}, nil
}

func (f *fakeFx) Verify(_ context.Context, d draft.Draft, _ time.Time) (draft.Evidence, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("verify %d", d.ID))
	return draft.Evidence{Ref: fmt.Sprint(d.ID)}, f.found, nil
}

func (f *fakeFx) Validate(context.Context, draft.Draft) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.refuse
}

func (f *fakeFx) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// moveClock is a clock tests move.
type moveClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *moveClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *moveClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

type outboxRig struct {
	*tasksRig
	fx    *fakeFx
	o     *outbox.Service
	clock *moveClock
}

// newOutboxRig serves the Outbox over the tasks rig: github publishes through fx, slack is a plugin with no
// publisher, and off names the plugins that are disabled.
func newOutboxRig(t testing.TB, off ...unit.ProviderID) *outboxRig {
	t.Helper()
	return newOutboxRigOn(t, nil, off...)
}

// heldDraftsView is a view over gates a user profile declares: the draft gates that wait on the user, and the
// approved ones whose delivery has not settled.
const heldDraftsView = "held-drafts"

// heldDraftsBody is the views.toml of a user layer that declares heldDraftsView.
const heldDraftsBody = `[views.held-drafts]
label         = "Held drafts"
summary       = "Draft gates that wait on you, and approved drafts still sending or that failed to send."
over          = "gates"
when          = "gate.kind == 'draft' && (gate.status == 'open' || gate.delivery in ['sending', 'failed'])"
hide_disabled = true
opens         = { view = "needs-you", kind = "send-draft" }
`

// heldDraftsLoaded is the bundled profile with a user layer that declares heldDraftsView.
func heldDraftsLoaded(t testing.TB) func() *intentload.Loaded {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, intentload.ViewsFile), []byte(heldDraftsBody), 0o600); err != nil {
		t.Fatal(err)
	}
	base, err := turn.Base()
	if err != nil {
		t.Fatal(err)
	}
	l, problems := intentload.Load(append(profile.BundledChain(), profile.Layer{Name: "user", Dir: dir}), turn.BundledFS(), base, turn.CheckTemplate)
	if len(problems) > 0 {
		t.Fatal(problems.Error())
	}
	return func() *intentload.Loaded { return l }
}

// newGatesViewRig is newOutboxRig over heldDraftsLoaded.
func newGatesViewRig(t testing.TB, off ...unit.ProviderID) *outboxRig {
	t.Helper()
	return newOutboxRigOn(t, heldDraftsLoaded(t), off...)
}

func newOutboxRigOn(t testing.TB, loaded func() *intentload.Loaded, off ...unit.ProviderID) *outboxRig {
	t.Helper()
	r := &outboxRig{fx: &fakeFx{}, clock: &moveClock{now: tasksNow}}
	r.tasksRig = newTasksRig(t, func(d *Deps) {
		if loaded != nil {
			d.Intents = loaded
		}
		if len(off) > 0 {
			d.PluginEnabled = func(p unit.ProviderID) bool { return !slices.Contains(off, p) }
		}
	})
	st := r.db.Gates(r.clock.Now)
	svc := gates.New(gates.Deps{Store: st, Reader: st, Profile: profileGates{r.s.loaded().Gates}, Clock: r.clock,
		Publisher: publishTo(func(ctx context.Context, g gate.Gate) error { return r.o.Publish(ctx, g) })})
	r.s.deps.Gates, r.s.deps.GateReader = svc, st
	r.o = &outbox.Service{Kinds: bundledtest.Shapes{}, Store: r.db.Drafts(), Gates: rigGates{svc, st}, Clock: r.clock, Effects: func(p unit.ProviderID) (port.Effects, error) {
		if p == unit.GitHub && !slices.Contains(off, p) {
			return r.fx, nil
		}
		return nil, fmt.Errorf("%w: %s", outbox.ErrDisabled, p)
	}, Posts: func(d draft.Delivery) bool { return d == draft.Delivery("comment") }}
	r.o.OnSent = append(r.o.OnSent, r.s.RuleSent)
	r.s.deps.Outbox = r.o
	r.s.registerOutbox()
	return r
}

func (r *outboxRig) propose(t *testing.T, u unit.Unit, text string, mode draft.ApprovalMode) draft.Draft {
	t.Helper()
	a := draft.Approval{Mode: mode}
	if mode == draft.Delay {
		a.Window = time.Minute
	}
	d, err := r.o.Propose(context.Background(), outbox.Proposal{Unit: u, Kind: draft.Kind("reply"), Text: text,
		Origin: draft.Origin{Kind: draft.OriginAuto, Rule: "test", Key: text}, Policy: draft.Fixed(a)})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type publishTo func(ctx context.Context, g gate.Gate) error

func (p publishTo) Publish(ctx context.Context, g gate.Gate) error { return p(ctx, g) }

type rigGates struct {
	*gates.Service
	r gates.Reader
}

func (g rigGates) Where(ctx context.Context, q gates.Query) ([]gate.Gate, error) {
	return g.r.Where(ctx, q)
}

// stored puts d in the store as is, for states no service call reaches here, with the gate its state implies: open
// while it is held, approved by a person once it is queued, none once it is dropped.
func (r *outboxRig) stored(t *testing.T, d draft.Draft) draft.Draft {
	t.Helper()
	ctx := context.Background()
	if d.Kind == "" {
		d.Kind = draft.Kind("reply")
	}
	d.Original = d.Text
	d.CreatedAt, d.UpdatedAt = r.clock.Now(), r.clock.Now()
	got, err := r.db.Drafts().Insert(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	g := gate.Gate{Kind: gate.KindDraft, Unit: got.Unit, Subject: strconv.FormatInt(int64(got.ID), 10), ApprovedRev: got.Rev}
	switch got.State {
	case draft.Held:
		_, err = r.s.deps.Gates.Open(ctx, g, nil)
	case draft.Dropped:
	default:
		st := r.db.Gates(r.clock.Now)
		g.Name, g.Intents = "draft", []string{"approve", "discard"}
		var opened gate.Gate
		if opened, err = st.Open(ctx, g); err == nil {
			if _, err = st.Resolve(ctx, opened.ID, gates.Resolution{Status: gate.Approved, Intent: "approve", By: task.ActorPerson}); err == nil {
				err = st.Applied(ctx, opened.ID)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// act runs action on draft id as a client does: approve and discard resolve its open gate, the rest, and a
// discard of a draft its gate approved, run its task's verb. body is the action's arguments.
func (r *outboxRig) act(t *testing.T, id draft.ID, action, body string) (int, api.Draft, string) {
	t.Helper()
	var a struct {
		Rev       *int64  `json:"rev"`
		Text      *string `json:"text"`
		Reason    string  `json:"reason"`
		Confirm   bool    `json:"confirm"`
		Broadcast *bool   `json:"broadcast"`
	}
	if err := json.Unmarshal([]byte(cmp.Or(body, "{}")), &a); err != nil {
		t.Fatal(err)
	}
	args := map[string]string{}
	if a.Rev != nil {
		args["rev"] = strconv.FormatInt(*a.Rev, 10)
	}
	if a.Text != nil {
		args["text"] = *a.Text
	}
	if a.Reason != "" {
		args["reason"] = a.Reason
	}
	if a.Confirm {
		args["confirm"] = "true"
	}
	if a.Broadcast != nil {
		args["broadcast"] = strconv.FormatBool(*a.Broadcast)
	}
	req, _ := json.Marshal(api.TaskRequest{Args: args, Source: "cli"})
	var path string
	d, err := r.o.Store.Get(context.Background(), id)
	g, open, _ := r.o.GateOf(context.Background(), d)
	switch {
	case err != nil:
		path = api.TaskPath("draft:"+strconv.FormatInt(int64(id), 10), action)
	case (action == "approve" || action == "discard") && open && g.Status == gate.Open:
		path = api.GatesPath + "/" + strconv.FormatInt(g.ID, 10) + "/" + action
	case action == "discard":
		path = api.TaskPath("draft:"+strconv.FormatInt(int64(id), 10), "dismiss")
	default:
		path = api.TaskPath("draft:"+strconv.FormatInt(int64(id), 10), action)
	}
	rec := post(t, r.s, path, string(req))
	var got api.Draft
	if rec.Code == 200 {
		var res api.DraftsResponse
		if code := get(t, r.s, api.Drafts+"?id="+strconv.FormatInt(int64(id), 10), &res); code != 200 || len(res.Drafts) != 1 {
			t.Fatalf("reading draft %d back: %d", id, code)
		}
		got = res.Drafts[0]
	}
	return rec.Code, got, rec.Body.String()
}

func TestDraftsListByState(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	first := r.propose(t, r7u, "first", draft.Wait)
	r.clock.set(tasksNow.Add(time.Minute))
	second := r.propose(t, r7u, "second\nmore", draft.Wait)
	r.propose(t, r7u, "watched", draft.DryRun)
	var res api.DraftsResponse
	if code := get(t, r.s, api.Drafts+"?state=held", &res); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	var ids []int64
	for _, d := range res.Drafts {
		ids = append(ids, d.ID)
		if d.State != "held" || d.Unit != "github/acme/api#7" || d.Gate == 0 || d.Deadline != nil || d.Intents["approved"] != "approve" ||
			d.Intents["rejected"] != "discard" || len(d.Actions) != 3 {
			t.Errorf("draft %+v", d)
		}
	}
	if !slices.Equal(ids, []int64{int64(second.ID), int64(first.ID)}) {
		t.Fatalf("ids %v, want newest first", ids)
	}
	if code := get(t, r.s, api.Drafts+"?state=nope", nil); code != 400 {
		t.Fatalf("unknown state: %d", code)
	}
	var one api.DraftsResponse
	if code := get(t, r.s, api.Drafts+"?id="+strconv.FormatInt(int64(second.ID), 10), &one); code != 200 || len(one.Drafts) != 1 || one.Drafts[0].Text != "second\nmore" {
		t.Fatalf("GET one: %d %+v", code, one)
	}
}

func TestDraftsServeWhyAndLanguage(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	if _, err := r.o.Propose(context.Background(), outbox.Proposal{Unit: r7u, Kind: draft.Kind("reply"), Text: "any news?", Why: "w", Language: "pt",
		Origin: draft.Origin{Kind: draft.OriginAuto, Rule: "test", Key: "k"}, Policy: draft.Fixed(draft.Approval{Mode: draft.Wait})}); err != nil {
		t.Fatal(err)
	}
	var res api.DraftsResponse
	if code := get(t, r.s, api.Drafts, &res); code != 200 || len(res.Drafts) != 1 {
		t.Fatalf("GET: %d %+v", code, res)
	}
	if d := res.Drafts[0]; d.Why != "w" || d.Language != "pt" {
		t.Fatalf("why %q language %q", d.Why, d.Language)
	}
}

func TestApproveWithEditedText(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.propose(t, r7u, "Thanks, merging", draft.Wait)
	code, got, body := r.act(t, d.ID, "approve", `{"rev":1,"text":"Thanks! Merging now."}`)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if got.State != "queued" || got.Text != "Thanks! Merging now." || got.Original != "Thanks, merging" || !got.Edited || got.Intents != nil {
		t.Fatalf("approved %+v", got)
	}
	if calls := r.fx.seen(); len(calls) != 0 {
		t.Fatalf("the route published: %v", calls)
	}
}

func TestApproveAnswers409WhenPluginDisabled(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t, "slack")
	d := r.stored(t, draft.Draft{Unit: slackUnit, Text: "hi", State: draft.Held})
	code, _, body := r.act(t, d.ID, "approve", `{}`)
	var e struct{ Error, Plugin string }
	json.Unmarshal([]byte(body), &e)
	if code != 409 || e.Plugin != "slack" || e.Error != "slack is disabled" {
		t.Fatalf("%d %s", code, body)
	}
	if got, _ := r.o.Store.Get(context.Background(), d.ID); got.State != draft.Held {
		t.Fatalf("state %s", got.State)
	}
}

func TestEditTurnsAThreadReplysBroadcastOnAndOff(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	d := r.propose(t, r7u, "hello", draft.Wait)
	if code, _, body := r.act(t, d.ID, "edit", `{"broadcast":true,"rev":1}`); code != 400 || !strings.Contains(body, "no thread") {
		t.Fatalf("broadcast on a draft in no thread: %d %s", code, body)
	}
	if code, _, body := r.act(t, d.ID, "edit", `{"text":"changed","broadcast":true,"rev":1}`); code != 400 {
		t.Fatalf("text and a refused broadcast: %d %s", code, body)
	}
	if stored, _ := r.o.Store.Get(ctx, d.ID); stored.Text != "hello" {
		t.Fatalf("a refused edit saved its text: %+v", stored)
	}
	d, _ = r.o.Store.Get(ctx, d.ID)
	d.Broadcast = draft.BroadcastOn
	if _, err := r.o.Store.Update(ctx, d, draft.Held); err != nil {
		t.Fatal(err)
	}
	cur, _ := r.o.Store.Get(ctx, d.ID)
	code, got, body := r.act(t, d.ID, "edit", fmt.Sprintf(`{"broadcast":false,"rev":%d}`, cur.Rev))
	if code != 200 || got.Broadcast != "off" {
		t.Fatalf("broadcast off: %d %s", code, body)
	}
	if stored, _ := r.o.Store.Get(ctx, d.ID); stored.Broadcast != draft.BroadcastOff || stored.Text != "hello" {
		t.Fatalf("stored %+v", stored)
	}
	if code, _, body := r.act(t, d.ID, "edit", fmt.Sprintf(`{"broadcast":true,"text":"hello there","rev":%d}`, got.Rev)); code != 200 {
		t.Fatalf("text and broadcast: %d %s", code, body)
	}
	if stored, _ := r.o.Store.Get(ctx, d.ID); stored.Broadcast != draft.BroadcastOn || stored.Text != "hello there" {
		t.Fatalf("stored %+v", stored)
	}
}

func TestDraftActionStatuses(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.propose(t, r7u, "hello", draft.Wait)
	cases := []struct {
		name   string
		id     draft.ID
		action string
		body   string
		code   int
		has    string
	}{
		{"retry of a held draft", d.ID, "retry", `{"rev":1}`, 409, "held"},
		{"unknown id", 999, "approve", `{}`, 404, "draft:999"},
		{"empty text", d.ID, "edit", `{"text":"  ","rev":1}`, 400, "empty text"},
		{"edit without text", d.ID, "edit", `{"rev":1}`, 400, "text"},
		{"edit without rev", d.ID, "edit", `{"text":"x"}`, 400, "rev"},
		{"unknown verb", d.ID, "post", `{}`, 400, "unknown verb"},
	}
	for _, c := range cases {
		code, _, body := r.act(t, c.id, c.action, c.body)
		if code != c.code || !strings.Contains(body, c.has) {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
	}
	if code, got, body := r.act(t, d.ID, "discard", `{}`); code != 200 || got.State != "dropped" || got.Reason != "user" {
		t.Fatalf("discard: %d %s", code, body)
	}
	if code, _, body := r.act(t, d.ID, "approve", `{"rev":1,"text":"x"}`); code != 409 || !strings.Contains(body, "rejected") {
		t.Fatalf("approve of a dropped draft: %d %s", code, body)
	}
	if code := get(t, r.s, api.Drafts+"?id=x", nil); code != 400 {
		t.Fatalf("GET a bad id: %d", code)
	}
}

func TestADroppedDraftCarriesItsReasonInWords(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.propose(t, r7u, "hello", draft.Wait)
	if _, err := r.o.Withdraw(context.Background(), d.ID, draft.WithdrawOutside); err != nil {
		t.Fatal(err)
	}
	var got api.Draft
	if code := r.getDraft(t, d.ID, &got); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	if got.Reason != draft.WithdrawOutside || got.ReasonText != "it addressed someone who cannot read that conversation" {
		t.Fatalf("reason %q in words %q", got.Reason, got.ReasonText)
	}
}

func TestADraftInAPersonsOwnConversationSaysWhichConversationItQuotes(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	person := "github:octocat"
	quoting, err := r.o.Propose(ctx, outbox.Proposal{Unit: r7u, Kind: draft.Kind("reply"), Text: "any news?", Target: person,
		Origin: draft.Origin{Kind: draft.OriginAuto, Workflow: "nudges", Rule: "nudges", Key: r7u.String() + ":" + person}, Policy: draft.Fixed(draft.Approval{Mode: draft.Wait})})
	if err != nil {
		t.Fatal(err)
	}
	plain := r.propose(t, r7u, "hello", draft.Wait)
	var got api.Draft
	if code := r.getDraft(t, quoting.ID, &got); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	if !strings.HasPrefix(got.Quoted, "Quotes an item of ") || !strings.Contains(got.Quoted, cmp.Or(got.Label, r7u.String())) {
		t.Fatalf("quoted %q, want the catalog's words naming %q", got.Quoted, cmp.Or(got.Label, r7u.String()))
	}
	if code := r.getDraft(t, plain.ID, &got); code != 200 || got.Quoted != "" {
		t.Fatalf("a draft on its own conversation says %q", got.Quoted)
	}
}

func TestEnabledPluginWithoutPublisherAnswers409(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.stored(t, draft.Draft{Unit: slackUnit, Text: "hi", State: draft.Held})
	code, _, body := r.act(t, d.ID, "approve", `{"rev":1}`)
	var e struct{ Error, Plugin string }
	json.Unmarshal([]byte(body), &e)
	if code != 409 || e.Plugin != "slack" {
		t.Fatalf("%d %s", code, body)
	}
}

// draftClock records the sender's waits and fires them when the test says.
type draftClock struct {
	waits chan time.Duration
	fire  chan time.Time
}

func (c draftClock) Now() time.Time { return tasksNow }

func (c draftClock) After(d time.Duration) <-chan time.Time {
	c.waits <- d
	return c.fire
}

func (r *outboxRig) startSender(t *testing.T) draftClock {
	t.Helper()
	clock := draftClock{waits: make(chan time.Duration, 16), fire: make(chan time.Time)}
	r.s.draftClock = clock
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.s.sendDrafts(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return clock
}

func (c draftClock) next(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("the sender never waited")
		return 0
	}
}

func TestApprovedDraftPublishesOnWake(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.fx.posted = make(chan draft.ID, 4)
	d := r.propose(t, r7u, "ship it", draft.Wait)
	clock := r.startSender(t)
	if w := clock.next(t); w != draftWatchdog {
		t.Fatalf("idle wait %v", w)
	}
	if code, _, body := r.act(t, d.ID, "approve", `{"rev":1}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	select {
	case id := <-r.fx.posted:
		if id != d.ID {
			t.Fatalf("published %d", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the approval did not wake the sender")
	}
	waitUntil(t, "the draft is sent", func() bool {
		got, _ := r.o.Store.Get(context.Background(), d.ID)
		return got.State == draft.Sent
	})
	if calls := r.fx.seen(); !slices.Equal(calls, []string{fmt.Sprintf("publish %d", d.ID)}) {
		t.Fatalf("calls %v", calls)
	}
}

func TestADelayDraftIsSentOnceItsGateWindowPasses(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.fx.posted = make(chan draft.ID, 4)
	d := r.propose(t, r7u, "auto", draft.Delay)
	clock := r.startSender(t)
	if w := clock.next(t); w != draftWatchdog {
		t.Fatalf("idle wait %v", w)
	}
	if len(r.fx.seen()) != 0 {
		t.Fatal("published before the window passed")
	}
	r.clock.set(tasksNow.Add(time.Minute))
	if err := r.s.deps.Gates.Tick(context.Background(), r.clock.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-r.fx.posted:
		if id != d.ID {
			t.Fatalf("published %d", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the gate's release did not wake the sender")
	}
	g, _, _ := r.o.GateOf(context.Background(), d)
	if g.Status != gate.Approved || g.Rule != gates.RuleWindow {
		t.Fatalf("gate %+v", g)
	}
}

func TestSenderRecoversBeforePublishing(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.fx.found = true
	stuck := r.stored(t, draft.Draft{Unit: r7u, Text: "was sending", State: draft.Sending, SendingAt: tasksNow})
	ready := r.stored(t, draft.Draft{Unit: r7u, Text: "approved", State: draft.Queued})
	clock := r.startSender(t)
	clock.next(t)
	want := []string{fmt.Sprintf("verify %d", stuck.ID), fmt.Sprintf("publish %d", ready.ID)}
	if calls := r.fx.seen(); !slices.Equal(calls, want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
	if got, _ := r.o.Store.Get(context.Background(), stuck.ID); got.State != draft.Sent {
		t.Fatalf("the recovered draft is %s", got.State)
	}
}

// broadcastingFx places every draft as a thread reply that broadcasts.
type broadcastingFx struct{ *fakeFx }

func (broadcastingFx) Place(context.Context, draft.Draft) (draft.Placed, error) {
	return draft.Placed{Broadcast: draft.BroadcastOn}, nil
}

func TestSenderPlacesTheBroadcastOfDraftsHeldBeforeBroadcastsAtStart(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	held := r.propose(t, r7u, "from before", draft.Wait)
	r.o.Effects = func(unit.ProviderID) (port.Effects, error) { return broadcastingFx{r.fx}, nil }
	clock := r.startSender(t)
	clock.next(t)
	if got, _ := r.o.Store.Get(context.Background(), held.ID); got.Broadcast != draft.BroadcastOn || got.State != draft.Held {
		t.Fatalf("held draft %+v", got)
	}
}

func TestAViewOverGatesListsOpenDrafts(t *testing.T) {
	t.Parallel()
	r := newGatesViewRig(t)
	a := r.propose(t, r7u, "one", draft.Wait)
	b := r.propose(t, r7u, "two\nsecond line", draft.Wait)
	sent := r.propose(t, r7u, "three", draft.Wait)
	if code, _, body := r.act(t, sent.ID, "approve", `{"rev":1}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if _, _, err := r.o.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := r.page(t, "view=held-drafts")
	if got, want := taskIDs(p.Tasks), []string{fmt.Sprintf("draft:%d", a.ID), fmt.Sprintf("draft:%d", b.ID)}; !slices.Equal(got, want) {
		t.Fatalf("tasks %v, want %v", got, want)
	}
	e := p.Tasks[1]
	if ed, ok := e.DraftOf(); !ok || ed.ID != int64(b.ID) || e.Title != "reply on acme/api#7: two" || !slices.Equal(e.Units, []unit.Unit{r7u}) ||
		!slices.Equal(e.UnitLabels, []string{"acme/api#7"}) {
		t.Fatalf("task %+v", e)
	}
	if p.Counters.Views[heldDraftsView] != 2 {
		t.Fatalf("counters %+v", p.Counters)
	}
	var c api.Counters
	if get(t, r.s, api.CountersPath, &c); c.Views[heldDraftsView] != 2 {
		t.Fatalf("counters route %+v", c)
	}
	var detail api.TaskView
	code := get(t, r.s, api.TaskPath(e.ID), &detail)
	if dd, ok := detail.DraftOf(); code != 200 || !ok || dd.Text != "two\nsecond line" {
		t.Fatalf("detail %d %+v", code, detail)
	}
	verbs := map[string]bool{}
	for _, v := range detail.Verbs {
		verbs[v.Verb] = v.Enabled
	}
	if !verbs["approve"] || !verbs["edit"] || !verbs["dismiss"] || verbs["retry"] || verbs["next"] || verbs["done"] {
		t.Fatalf("verbs %+v", detail.Verbs)
	}
	if p := r.page(t, "view=held-drafts&context=@reply"); len(p.Tasks) != 0 {
		t.Fatalf("a context filter keeps %v", taskIDs(p.Tasks))
	}
}

func TestSendingDraftStaysVisibleBeforeRecovery(t *testing.T) {
	t.Parallel()
	r := newGatesViewRig(t)
	d := r.stored(t, draft.Draft{Unit: r7u, Text: "in flight", State: draft.Sending, SendingAt: tasksNow})
	p := r.page(t, "view=held-drafts")
	if !slices.Equal(taskIDs(p.Tasks), []string{fmt.Sprintf("draft:%d", d.ID)}) || p.Counters.Views[heldDraftsView] != 1 {
		t.Fatalf("tasks %v counters %+v", taskIDs(p.Tasks), p.Counters)
	}
	for _, v := range p.Tasks[0].Verbs {
		if v.Enabled {
			t.Errorf("%s enabled on a sending draft", v.Verb)
		}
	}
}

// getDraft reads draft id into d, as GET drafts?id= serves it, and answers the status.
func (r *outboxRig) getDraft(t *testing.T, id draft.ID, d *api.Draft) int {
	t.Helper()
	var res api.DraftsResponse
	code := get(t, r.s, api.Drafts+"?id="+strconv.FormatInt(int64(id), 10), &res)
	if code == 200 && len(res.Drafts) == 1 {
		*d = res.Drafts[0]
	}
	return code
}

func (r *outboxRig) verb(t *testing.T, id draft.ID, verb, args string) (int, string) {
	t.Helper()
	rec := post(t, r.s, api.TaskPath(fmt.Sprintf("draft:%d", id), verb), `{"source":"cockpit","args":`+args+`}`)
	return rec.Code, rec.Body.String()
}

func TestOutboxVerbsActOnTheDraft(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	a := r.propose(t, r7u, "approve me", draft.Wait)
	if code, body := r.verb(t, a.ID, "approve", `{"rev":"1","text":"approved text"}`); code != 200 || !strings.Contains(body, `"state":"next"`) {
		t.Fatalf("approve: %d %s", code, body)
	}
	if got, _ := r.o.Store.Get(ctx, a.ID); got.State != draft.Queued || got.Text != "approved text" {
		t.Fatalf("approved %+v", got)
	}
	if code, body := r.verb(t, a.ID, "approve", `{"rev":"1","text":"again"}`); code != 409 {
		t.Fatalf("approve twice: %d %s", code, body)
	}
	b := r.propose(t, r7u, "drop me", draft.Wait)
	if code, body := r.verb(t, b.ID, "dismiss", `{}`); code != 200 {
		t.Fatalf("dismiss: %d %s", code, body)
	}
	if got, _ := r.o.Store.Get(ctx, b.ID); got.State != draft.Dropped || got.Reason != "user" {
		t.Fatalf("dismissed %+v", got)
	}
	c := r.stored(t, draft.Draft{Unit: r7u, Text: "maybe out", State: draft.Failed, Error: outbox.NotConfirmed, Cause: draft.CauseUnconfirmed})
	code, body := r.verb(t, c.ID, "retry", fmt.Sprintf(`{"rev":"%d"}`, c.Rev))
	if code != 409 || !strings.Contains(body, "confirm") {
		t.Fatalf("retry without confirm: %d %s", code, body)
	}
	if code, body := r.verb(t, c.ID, "retry", fmt.Sprintf(`{"confirm":"true","rev":"%d"}`, c.Rev)); code != 200 {
		t.Fatalf("retry: %d %s", code, body)
	}
	if code, body := r.verb(t, c.ID, "edit", fmt.Sprintf(`{"text":"x","rev":"%d"}`, c.Rev)); code != 409 {
		t.Fatalf("edit of an approved draft: %d %s", code, body)
	}
	if code, body := r.verb(t, 999, "approve", `{}`); code != 404 {
		t.Fatalf("unknown draft: %d %s", code, body)
	}
	if code, body := r.verb(t, a.ID, "next", `{}`); code != 409 {
		t.Fatalf("next on a draft: %d %s", code, body)
	}
}

func TestOutboxVerbsRefuseADisabledPlugin(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t, "slack")
	d := r.stored(t, draft.Draft{Unit: slackUnit, Text: "hi", State: draft.Held})
	code, body := r.verb(t, d.ID, "approve", `{}`)
	if code != 409 || !strings.Contains(body, `"plugin":"slack"`) {
		t.Fatalf("%d %s", code, body)
	}
}

func TestObservedDraftIsInNoViewOverGates(t *testing.T) {
	t.Parallel()
	r := newGatesViewRig(t)
	r.propose(t, r7u, "watch only", draft.DryRun)
	p := r.page(t, "view=held-drafts")
	if len(p.Tasks) != 0 || p.Counters.Views[heldDraftsView] != 0 {
		t.Fatalf("tasks %v counters %+v", taskIDs(p.Tasks), p.Counters)
	}
}

func TestCatalogServesDraftActions(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	var res api.ActionsResponse
	if code := get(t, r.s, api.Actions, &res); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	want := map[string]string{"draft.edit": "edit", "draft.retry": "retry"}
	for id, verb := range want {
		i := slices.IndexFunc(res.Specs, func(s api.ActionSpec) bool { return s.ID == id })
		if i < 0 {
			t.Errorf("%s is not served", id)
			continue
		}
		if s := res.Specs[i]; s.Scope != catalog.ScopeDraft || s.Key != "" || s.Verb != verb || s.Plugin != "" {
			t.Errorf("%s served as %+v", id, s)
		}
	}
	for _, s := range []keys.Surface{keys.Web, keys.TUI} {
		var dispatch map[string]string
		for _, b := range keys.Core {
			if b.Context == keys.List && slices.Contains(b.Surfaces, s) {
				if dispatch == nil {
					dispatch = map[string]string{}
				}
				dispatch[b.Key] = b.Action
			}
		}
		if dispatch["a"] != "approve" || dispatch["Backspace"] != "dismiss" {
			t.Errorf("%s: the core keys dispatch %v", s, dispatch)
		}
	}
}

func TestDraftActionsDisabledWithPlugin(t *testing.T) {
	t.Parallel()
	r := newGatesViewRig(t, "slack")
	d := r.stored(t, draft.Draft{Unit: slackUnit, Text: "hi", State: draft.Held})
	var got api.Draft
	if code := r.getDraft(t, d.ID, &got); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	if len(got.Actions) != 3 {
		t.Fatalf("actions %+v", got.Actions)
	}
	for _, st := range got.Actions {
		if st.Enabled || st.Reason != "slack is disabled" {
			t.Errorf("state %+v", st)
		}
	}
	if p := r.page(t, "view=held-drafts"); len(p.Tasks) != 0 || p.Counters.Views[heldDraftsView] != 0 {
		t.Fatalf("a disabled plugin's draft stays in a view over gates: %v", taskIDs(p.Tasks))
	}
}

func TestApproveRefusesAStaleRev(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"route", "task verb"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			r := newOutboxRig(t)
			d := r.propose(t, r7u, "as seen", draft.Wait)
			var seen api.Draft
			r.getDraft(t, d.ID, &seen)
			if code, _, body := r.act(t, d.ID, "edit", `{"text":"swapped by someone","rev":1}`); code != 200 {
				t.Fatalf("edit: %d %s", code, body)
			}
			var code int
			var body string
			if path == "route" {
				code, _, body = r.act(t, d.ID, "approve", fmt.Sprintf(`{"rev":%d}`, seen.Rev))
			} else {
				code, body = r.verb(t, d.ID, "approve", fmt.Sprintf(`{"rev":"%d"}`, seen.Rev))
			}
			if code != 409 || !strings.Contains(body, "changed since you saw it") {
				t.Fatalf("%d %s", code, body)
			}
			if got, _ := r.o.Store.Get(context.Background(), d.ID); got.State != draft.Held {
				t.Fatalf("state %s", got.State)
			}
			old := api.GatesPath + "/" + strconv.FormatInt(seen.Gate, 10) + "/approve"
			if rec := post(t, r.s, old, `{"source":"cli"}`); rec.Code != 409 {
				t.Fatalf("approving the gate the edit superseded: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestApproveWithRevPostsTheTextAtThatRev(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.propose(t, r7u, "as seen", draft.Wait)
	var seen api.Draft
	r.getDraft(t, d.ID, &seen)
	code, got, body := r.act(t, d.ID, "approve", fmt.Sprintf(`{"rev":%d}`, seen.Rev))
	if code != 200 || got.State != "queued" || got.Text != "as seen" || got.Edited {
		t.Fatalf("%d %s", code, body)
	}
}

func TestTheDraftVerbNeedsTheRevAndTheGatePathItsGate(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.propose(t, r7u, "x", draft.Wait)
	if code, body := r.verb(t, d.ID, "approve", `{}`); code != 400 || !strings.Contains(body, "takes the rev") {
		t.Fatalf("task verb: %d %s", code, body)
	}
	if code, body := r.verb(t, d.ID, "approve", `{"text":"typed"}`); code != 400 {
		t.Fatalf("text without rev: %d %s", code, body)
	}
	if code, got, body := r.act(t, d.ID, "approve", `{}`); code != 200 || got.State != "queued" || got.Text != "x" {
		t.Fatalf("the gate path approves the gate it names: %d %s", code, body)
	}
}

func TestRetryRefusesAStaleRev(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := r.stored(t, draft.Draft{Unit: r7u, Text: "failed once", State: draft.Failed, Error: "refused"})
	if code, _, body := r.act(t, d.ID, "retry", `{}`); code != 400 || !strings.Contains(body, "rev") {
		t.Fatalf("no rev: %d %s", code, body)
	}
	if code, _, body := r.act(t, d.ID, "edit", fmt.Sprintf(`{"text":"swapped","rev":%d}`, d.Rev)); code != 200 {
		t.Fatalf("edit: %d %s", code, body)
	}
	if code, _, body := r.act(t, d.ID, "retry", fmt.Sprintf(`{"rev":%d}`, d.Rev)); code != 409 || !strings.Contains(body, "changed since you saw it") {
		t.Fatalf("route: %d %s", code, body)
	}
	if code, body := r.verb(t, d.ID, "retry", fmt.Sprintf(`{"rev":"%d"}`, d.Rev)); code != 409 || !strings.Contains(body, "changed since you saw it") {
		t.Fatalf("task verb: %d %s", code, body)
	}
	if code, body := r.verb(t, d.ID, "retry", fmt.Sprintf(`{"rev":"%d"}`, d.Rev+1)); code != 409 {
		t.Fatalf("a retry of the edit, which waits on its own gate: %d %s", code, body)
	}
	if code, body := r.verb(t, d.ID, "approve", fmt.Sprintf(`{"rev":"%d"}`, d.Rev+1)); code != 200 {
		t.Fatalf("approving the edit at its rev: %d %s", code, body)
	}
}

func TestDraftsShowWhereTheyPost(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.fx.whereErr = errors.New("not logged in")
	failed := r.propose(t, r7u, "hi", draft.Wait)
	var one api.Draft
	for range 2 {
		if code := r.getDraft(t, failed.ID, &one); code != 200 || one.Where != "" {
			t.Fatalf("a failing Where: %d %+v", code, one)
		}
	}
	if n := r.fx.whereCalls(); n != 1 {
		t.Fatalf("a failed lookup ran %d times, want it kept for a while", n)
	}
	r.fx.whereErr = nil
	d := r.propose(t, r7u, "there", draft.Wait)
	want := `#general in the thread "acme/api#7"`
	var res api.DraftsResponse
	if code := get(t, r.s, api.Drafts, &res); code != 200 || len(res.Drafts) != 2 || res.Drafts[0].Where != want || res.Drafts[1].Where != "" {
		t.Fatalf("list: %d %+v", code, res)
	}
	if code := r.getDraft(t, d.ID, &one); code != 200 || one.Where != want {
		t.Fatalf("one: %d %+v", code, one)
	}
	if n := r.fx.whereCalls(); n != 2 {
		t.Fatalf("Where ran %d times, want once per draft", n)
	}
	sent := r.stored(t, draft.Draft{Unit: r7u, Text: "done", State: draft.Sent})
	if code := r.getDraft(t, sent.ID, &one); code != 200 || one.Where != "" || r.fx.whereCalls() != 2 {
		t.Fatalf("a sent draft resolved its destination: %+v", one)
	}
}

func TestAHeldPublisherCostsOnePageBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newGatesViewRig(t)
		const budget = 200 * time.Millisecond
		r.s.whereLookup, r.s.wherePage = time.Second, budget
		r.fx.whereHangs = true
		// The pull request's task holds the gates of the drafts proposed on it, as the daemon's gates service opens them.
		holder := task.ID("t-0000000000000007")
		r.put(t, task.Task{ID: holder, State: "next", Category: task.CategoryReady, Title: "the pull request", Units: []unit.Unit{r7u}})
		for i := range 5 {
			d := r.propose(t, r7u, fmt.Sprint("draft ", i), draft.Wait)
			if _, err := r.s.deps.Gates.Open(context.Background(), gate.Gate{Task: holder, Unit: r7u, Kind: gate.KindDraft, Subject: fmt.Sprint(d.ID)}, nil); err != nil {
				t.Fatal(err)
			}
		}
		for name, read := range map[string]func(){
			"a view over gates":     func() { r.page(t, "view=held-drafts") },
			"the task of the gates": func() { get(t, r.s, api.TaskPath("t-0000000000000007"), nil) },
			"the drafts":            func() { get(t, r.s, api.Drafts, nil) },
			"the gates":             func() { get(t, r.s, api.GatesPath, nil) },
			"the queue":             func() { get(t, r.s, api.QueueAllPath, nil) },
		} {
			r.s.draftWheres.Clear()
			start := time.Now()
			read()
			if took := time.Since(start); took != budget {
				t.Fatalf("%s took %v under a held publisher, want one page budget, %v", name, took, budget)
			}
		}
		before := r.fx.whereCalls()
		start := time.Now()
		p := r.page(t, "view=held-drafts")
		if took := time.Since(start); took != 0 || r.fx.whereCalls() != before {
			t.Fatalf("a refresh took %v and looked up %d again, want the failures kept", took, r.fx.whereCalls()-before)
		}
		for _, e := range p.Tasks {
			if d, ok := e.DraftOf(); !ok || d.Where != "" {
				t.Fatalf("task %+v", e)
			}
		}
	})
}

func TestDraftTitleNamesWhereItGoes(t *testing.T) {
	t.Parallel()
	u := unit.Unit{Provider: "slack", Key: "T0001/C0001/1700000000.000100"}
	if got := draftTitle(draft.Draft{Unit: u, Purpose: "reply", Text: "on it\nmore"}, "#general"); got != "reply on #general: on it" {
		t.Errorf("title %q", got)
	}
	if got := draftTitle(draft.Draft{Unit: u, Purpose: "react", Delivery: draft.Delivery("reaction"), Reaction: "eyes"}, "#general"); got != "react :eyes: on #general" {
		t.Errorf("title %q", got)
	}
}

type unitItems map[unit.Unit][]items.Item

func (u unitItems) Items(_ context.Context, x unit.Unit) ([]items.Item, error) { return u[x], nil }

// countedItems counts its item reads.
type countedItems struct {
	unitItems
	n *atomic.Int32
}

func (c countedItems) Items(ctx context.Context, u unit.Unit) ([]items.Item, error) {
	c.n.Add(1)
	return c.unitItems.Items(ctx, u)
}

func TestADraftWithNoItemsAndNoMentionReadsNoItems(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	n := &atomic.Int32{}
	r.s.deps.Items = countedItems{unitItems{r7u: {{ID: "i1", Summary: "s", State: items.Open}}}, n}
	r.propose(t, r7u, "no mention here", draft.Wait)
	var gs []api.GateView
	if code := get(t, r.s, api.GatesPath, &gs); code != 200 || len(gs) != 1 {
		t.Fatalf("%d %+v", code, gs)
	}
	var res api.DraftsResponse
	if code := get(t, r.s, api.Drafts, &res); code != 200 || len(res.Drafts) != 1 {
		t.Fatalf("%d %+v", code, res)
	}
	if got := n.Load(); got != 0 {
		t.Errorf("%d item reads, want none", got)
	}
}

func TestADraftNamesItsUnitTheMentionsAndTheItems(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.s.deps.Items = unitItems{r7u: {{ID: "i1", Summary: "Ship the export", State: items.Open, Kind: items.Request,
		WaitingOn: []items.Person{{Key: "slack:U0ANA", Name: "Ana Lima", Aliases: []string{"github:ana"}}}}}}
	d, err := r.o.Propose(context.Background(), outbox.Proposal{Unit: r7u, Items: []string{"i1"}, Kind: draft.Kind("nudge"), Text: "@{github:ana}, any news? cc @{github:bob}",
		Origin: draft.Origin{Kind: draft.OriginUser}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.s.readModel().Read(context.Background(), r7u); err != nil {
		t.Fatal(err)
	}
	var one api.Draft
	if code := r.getDraft(t, d.ID, &one); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	if one.Label != "acme/api#7" || one.Title == "" || one.Link == "" {
		t.Errorf("presentation %q %q %q", one.Label, one.Title, one.Link)
	}
	if !maps.Equal(one.Names, map[string]string{"github:ana": "Ana Lima"}) {
		t.Errorf("names %v", one.Names)
	}
	if len(one.ItemDetails) != 1 || one.ItemDetails[0].Summary != "Ship the export" || one.ItemDetails[0].State != "open" {
		t.Errorf("items %+v", one.ItemDetails)
	}
	var list api.DraftsResponse
	if code := get(t, r.s, api.Drafts, &list); code != 200 || len(list.Drafts) != 1 || list.Drafts[0].Names["github:ana"] != "Ana Lima" {
		t.Fatalf("list: %d %+v", code, list)
	}
}

// mentioning is a held nudge on r7u mentioning Ana and Bruno, each waited on by an item of the unit.
func mentioning(t *testing.T, r *outboxRig) draft.Draft {
	t.Helper()
	r.s.deps.Items = unitItems{r7u: {
		{ID: "i1", Summary: "Ship the export", State: items.Open, Kind: items.Request, WaitingOn: []items.Person{{Key: "slack:UANA", Name: "Ana Lima"}}},
		{ID: "i2", Summary: "Sign the deal", State: items.Open, Kind: items.Request, WaitingOn: []items.Person{{Key: "slack:UBRUNO", Name: "Bruno Melo"}}},
	}}
	d, err := r.o.Propose(context.Background(), outbox.Proposal{Unit: r7u, Items: []string{"i1", "i2"}, Kind: draft.Kind("nudge"),
		Text: "@{slack:UANA} @{slack:UBRUNO}, any news?", Origin: draft.Origin{Kind: draft.OriginUser}})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var bothNamed = map[string]string{"slack:UANA": "Ana Lima", "slack:UBRUNO": "Bruno Melo"}

func TestADraftTasksGateNamesItsMentions(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := mentioning(t, r)
	var v api.TaskView
	if code := get(t, r.s, api.TaskPath("draft:"+strconv.FormatInt(int64(d.ID), 10)), &v); code != 200 || len(v.Gates) != 1 {
		t.Fatalf("%d %+v", code, v.Gates)
	}
	var sub api.Draft
	if err := json.Unmarshal(v.Gates[0].Subject, &sub); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(sub.Names, bothNamed) || len(sub.ItemDetails) != 2 {
		t.Errorf("names %v, items %+v", sub.Names, sub.ItemDetails)
	}
}

func TestAGateViewOfADraftNamesItsMentions(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	mentioning(t, r)
	var gs []api.GateView
	if code := get(t, r.s, api.GatesPath, &gs); code != 200 || len(gs) != 1 {
		t.Fatalf("%d %+v", code, gs)
	}
	var sub api.Draft
	if err := json.Unmarshal(gs[0].Subject, &sub); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(sub.Names, bothNamed) {
		t.Errorf("names %v", sub.Names)
	}
}

func TestEveryMentionedPersonIsNamed(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	d := mentioning(t, r)
	var one api.Draft
	if code := r.getDraft(t, d.ID, &one); code != 200 || !maps.Equal(one.Names, bothNamed) {
		t.Fatalf("%d names %v", code, one.Names)
	}
}

func TestMentionNamesReadsEveryPersonOfTheItems(t *testing.T) {
	t.Parallel()
	its := []items.Item{{Requester: items.Person{Key: "slack:UREQ", Name: "Rita"},
		Assignees: []items.Person{{Key: "slack:UASG", Name: "Caio", Aliases: []string{"github:caio"}}},
		WaitingOn: []items.Person{{Key: "slack:UWAIT", Name: "Duda"}, {Key: "slack:UNONAME"}}}}
	got := mentionNames("@{slack:UREQ} @{github:caio} @{slack:UWAIT} @{slack:UNONAME} @{slack:UNOBODY}", its)
	if want := map[string]string{"slack:UREQ": "Rita", "github:caio": "Caio", "slack:UWAIT": "Duda"}; !maps.Equal(got, want) {
		t.Errorf("mentionNames = %v, want %v", got, want)
	}
	if got := mentionNames("no mention", its); got != nil {
		t.Errorf("no mention: %v, want nil", got)
	}
}

func BenchmarkMentionNamesOfAThreadsItems(b *testing.B) {
	its := make([]items.Item, 40)
	for i := range its {
		its[i] = items.Item{Requester: items.Person{Key: fmt.Sprintf("slack:UREQ%d", i), Name: "R"},
			WaitingOn: []items.Person{{Key: fmt.Sprintf("slack:UW%d", i), Name: "W", Aliases: []string{fmt.Sprintf("github:w%d", i)}}}}
	}
	text := "@{slack:UW1} @{slack:UW2} @{github:w3}, any news on these?\n- one\n- two\n- three"
	for b.Loop() {
		mentionNames(text, its)
	}
}

type takingFx struct{ *fakeFx }

func (takingFx) Takes(target string) bool { return strings.HasPrefix(target, "#") }

func TestADraftOnATaskActsThroughThePublisherOfItsTarget(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	r.o.Effects = func(p unit.ProviderID) (port.Effects, error) {
		if p == unit.GitHub {
			return takingFx{r.fx}, nil
		}
		return nil, fmt.Errorf("%w: %s", outbox.ErrDisabled, p)
	}
	r.o.Targets = []unit.ProviderID{unit.GitHub}
	r.put(t, task.Task{ID: "e1", State: "next", Category: task.CategoryReady, Title: "a task"})
	d := r.stored(t, draft.Draft{Unit: unit.Unit{Provider: unit.Task, Key: "e1"}, Target: "#general", Text: "hi", State: draft.Held})
	var got api.Draft
	if code := r.getDraft(t, d.ID, &got); code != 200 {
		t.Fatalf("GET: %d", code)
	}
	for _, st := range got.Actions {
		if st.ID == "draft.edit" && !st.Enabled {
			t.Errorf("state %+v", st)
		}
	}
	if got.Intents["approved"] == "" {
		t.Errorf("its gate offers no approval: %+v", got)
	}
	if code, _, body := r.act(t, d.ID, "approve", fmt.Sprintf(`{"rev":%d}`, got.Rev)); code != 200 {
		t.Fatalf("approve: %d %s", code, body)
	}
}

func TestADraftGateServesItsDraftAndItsDelivery(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	held := r.propose(t, r7u, "waits", draft.Wait)
	failed := r.propose(t, r7u, "fails", draft.Wait)
	if code, _, body := r.act(t, failed.ID, "approve", `{}`); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	r.fx.fail = errors.New("refused")
	if _, _, err := r.o.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	var gs []api.GateView
	if code := get(t, r.s, api.GatesPath+"?status=open,approved", &gs); code != 200 || len(gs) != 2 {
		t.Fatalf("%d %+v", code, gs)
	}
	for _, g := range gs {
		var d api.Draft
		if err := json.Unmarshal(g.Subject, &d); err != nil {
			t.Fatalf("gate %d's subject %s: %v", g.ID, g.Subject, err)
		}
		want := map[int64]string{int64(held.ID): "held", int64(failed.ID): "failed"}[d.ID]
		if g.Kind != "draft" || g.Delivery != want || d.State != want || d.Gate != g.ID {
			t.Errorf("gate %+v, draft %+v", g, d)
		}
	}
}

func TestAnAgentCannotChangeADraftThroughItsGate(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	d := r.propose(t, r7u, "the person's text", draft.Wait)
	g, _, _ := r.o.GateOf(ctx, d)
	path := api.GatesPath + "/" + strconv.FormatInt(g.ID, 10) + "/approve"
	for _, body := range []string{`{"source":"claude","args":{"text":"agent text"}}`, `{"source":"claude","args":{"text":"agent text","rev":"1"}}`, `{"source":"claude"}`} {
		if rec := postFrom(t, r.s, "term_1", path, body); rec.Code != 403 {
			t.Fatalf("an agent session's approval %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	got, _ := r.o.Store.Get(ctx, d.ID)
	after, _, _ := r.o.GateOf(ctx, got)
	if got.Text != "the person's text" || got.Rev != d.Rev || got.State != draft.Held || after.ID != g.ID || after.Status != gate.Open {
		t.Fatalf("the refused agent changed the draft %+v or its gate %+v", got, after)
	}
	if rec := post(t, r.s, path, `{"source":"cockpit"}`); rec.Code != 200 {
		t.Fatalf("the person's approval: %d %s", rec.Code, rec.Body)
	}
	if _, _, err := r.o.Send(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.o.Store.Get(ctx, d.ID); got.State != draft.Sent || got.Text != "the person's text" || got.Edited {
		t.Fatalf("the person approved %+v", got)
	}
}

func TestApprovingWithOtherTextApprovesTheGateItsEditOpened(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	d := r.propose(t, r7u, "first", draft.Wait)
	g, _, _ := r.o.GateOf(ctx, d)
	path := api.GatesPath + "/" + strconv.FormatInt(g.ID, 10) + "/approve"
	if rec := post(t, r.s, path, `{"source":"cockpit","args":{"text":"second","rev":"1"}}`); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got, _ := r.o.Store.Get(ctx, d.ID)
	ng, _, _ := r.o.GateOf(ctx, got)
	old, _ := r.s.deps.GateReader.Get(ctx, g.ID)
	if got.State != draft.Queued || got.Text != "second" || ng.ID == g.ID || ng.Status != gate.Approved || ng.By != task.ActorPerson || old.Status != gate.Superseded {
		t.Fatalf("draft %+v, its gate %+v, the gate the person saw %+v", got, ng, old)
	}
}

func TestTheSenderSettlesDraftsAndHeldTasksAtStart(t *testing.T) {
	t.Parallel()
	r := newOutboxRig(t)
	ctx := context.Background()
	st := r.db.Gates(r.clock.Now)
	svc := gates.New(gates.Deps{Store: st, Reader: st, Profile: profileGates{r.s.loaded().Gates}, Clock: r.clock, Tasks: r.s.deps.Tasks,
		Publisher: publishTo(func(ctx context.Context, g gate.Gate) error { return r.o.Publish(ctx, g) })})
	r.s.deps.Gates, r.o.Gates = svc, rigGates{svc, st}

	thread := unit.Unit{Provider: unit.GitHub, Key: "acme/api#8"}
	stranded, err := r.s.deps.Tasks.Open(ctx, coretasks.OpenRequest{Title: "Send this draft?", Unit: &thread, Origin: task.OriginGate})
	if err != nil {
		t.Fatal(err)
	}
	old, err := st.Open(ctx, gate.Gate{Kind: gate.KindDraft, Name: "draft", Unit: thread, Task: stranded.ID, Subject: "999"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Resolve(ctx, old.ID, gates.Resolution{Status: gate.Rejected, By: task.ActorPerson}); err != nil {
		t.Fatal(err)
	}
	taskless := r.stored(t, draft.Draft{Unit: r7u, Text: "any news?", State: draft.Held})

	clock := r.startSender(t)
	clock.next(t)
	if e, err := r.s.deps.Tasks.Task(ctx, stranded.ID); err != nil || e.Category != task.CategoryDropped {
		t.Errorf("the task left holding a discarded draft's gate is %s (%v), want dropped", e.Category, err)
	}
	g, ok, err := r.o.GateOf(ctx, taskless)
	if err != nil || !ok || g.Task == "" {
		t.Fatalf("the held draft's gate %+v %v %v", g, ok, err)
	}
	if d, _ := r.o.Store.Get(ctx, taskless.ID); d.Task != string(g.Task) {
		t.Errorf("the held draft of no task names %q, want its gate's task %s", d.Task, g.Task)
	}
}

// silentRig is an outbox rig whose drafts apply unit.closed and task.nudged, recorded in applied.
func silentRig(t *testing.T) (*outboxRig, *[]string) {
	t.Helper()
	r := newOutboxRig(t)
	var applied []string
	r.o.Silent = builtin.SilentEffect
	r.o.Applier = outbox.EffectApplier{Store: r.db.DraftEffects(), Clock: r.clock, Effects: func(_ unit.ProviderID, name string) (outbox.Effect, bool) {
		return func(context.Context, draft.Draft) error { applied = append(applied, name); return nil }, true
	}}
	return r, &applied
}

func (r *outboxRig) proposeWith(t *testing.T, effects ...string) draft.Draft {
	t.Helper()
	d, err := r.o.Propose(context.Background(), outbox.Proposal{Unit: r7u, Kind: draft.Kind("reply"), Text: "Closing this out", Effects: effects,
		Origin: draft.Origin{Kind: draft.OriginAuto, Workflow: "wf", Rule: "wf", Key: strings.Join(effects, ",")}, Policy: draft.Fixed(draft.Approval{Mode: draft.Wait})})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (r *outboxRig) closeSilently(t *testing.T, d draft.Draft, session string) *httptest.ResponseRecorder {
	t.Helper()
	req := apiRequest("POST", strings.Replace(api.DraftCloseSilently, "{id}", strconv.FormatInt(int64(d.ID), 10), 1),
		strings.NewReader(fmt.Sprintf(`{"rev":%d}`, d.Rev)))
	if session != "" {
		req.Header.Set(api.SessionHeader, session)
	}
	rec := httptest.NewRecorder()
	r.s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCloseSilentlyAppliesTheEffectsWithoutPosting(t *testing.T) {
	t.Parallel()
	r, applied := silentRig(t)
	d := r.proposeWith(t, builtin.EffectUnitClosed)
	rec := r.closeSilently(t, d, "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got api.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.State != "dropped" || got.Reason != draft.ReasonClosedSilently {
		t.Fatalf("%s %v", rec.Body, err)
	}
	stored, _ := r.o.Store.Get(context.Background(), d.ID)
	if !slices.Equal(*applied, []string{builtin.EffectUnitClosed}) || stored.EffectsAppliedAt.IsZero() || len(r.fx.calls) != 0 {
		t.Fatalf("applied %v at %v, publisher calls %v", *applied, stored.EffectsAppliedAt, r.fx.calls)
	}
	if g, _, _ := r.o.GateOf(context.Background(), stored); g.Status != gate.Rejected {
		t.Errorf("gate %s, want rejected", g.Status)
	}
}

func TestCloseSilentlyRefusesADraftWhoseEffectsAreNotSilent(t *testing.T) {
	t.Parallel()
	r, applied := silentRig(t)
	d := r.proposeWith(t, builtin.EffectTaskNudged)
	rec := r.closeSilently(t, d, "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "effect_posts") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	stored, _ := r.o.Store.Get(context.Background(), d.ID)
	if g, _, _ := r.o.GateOf(context.Background(), stored); stored.State != draft.Held || g.Status != gate.Open || len(*applied) != 0 {
		t.Fatalf("draft %s, gate %s, applied %v", stored.State, g.Status, *applied)
	}
}

func TestCloseSilentlyNeedsAPersonsClient(t *testing.T) {
	t.Parallel()
	r, applied := silentRig(t)
	d := r.proposeWith(t, builtin.EffectUnitClosed)
	if rec := r.closeSilently(t, d, "term_agent1"); rec.Code != 403 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	stored, _ := r.o.Store.Get(context.Background(), d.ID)
	if stored.State != draft.Held || len(*applied) != 0 {
		t.Fatalf("draft %s, applied %v", stored.State, *applied)
	}
}

func TestCloseSilentlyRefusesAStaleRev(t *testing.T) {
	t.Parallel()
	r, applied := silentRig(t)
	d := r.proposeWith(t, builtin.EffectUnitClosed)
	d.Rev++
	if rec := r.closeSilently(t, d, ""); rec.Code != 409 || len(*applied) != 0 {
		t.Fatalf("%d %s, applied %v", rec.Code, rec.Body, *applied)
	}
}

func TestADraftsActionsSayWhetherItsWorkflowIsSkipped(t *testing.T) {
	t.Parallel()
	r, _ := silentRig(t)
	sk := memSkips{}
	r.s.deps.Skips = sk
	d := r.proposeWith(t, builtin.EffectTaskNudged)
	state := func() api.ActionState {
		t.Helper()
		var one api.Draft
		if code := r.getDraft(t, d.ID, &one); code != 200 {
			t.Fatalf("GET %d", code)
		}
		for _, a := range one.Actions {
			if a.ID == catalog.DraftSkipWorkflow {
				return a
			}
		}
		t.Fatal("no skip-workflow action")
		return api.ActionState{}
	}
	if st := state(); !st.Enabled {
		t.Fatalf("before the skip: %+v", st)
	}
	sk[r7u] = []string{"wf"}
	if st := state(); st.Enabled {
		t.Fatalf("after the skip: %+v", st)
	}
}
