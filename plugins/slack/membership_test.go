package slack

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	dslack "github.com/wloophq/wloop/plugins/slack/domain"
	"github.com/wloophq/wloop/plugins/slack/draft"
	"github.com/wloophq/wloop/plugins/slack/send"
	"github.com/wloophq/wloop/plugins/slack/store"
)

func (f *fixture) storedChannel(t *testing.T, id string) store.ConversationRow {
	t.Helper()
	rows, err := f.db.Slack().Conversations(context.Background(), []string{id})
	if err != nil || len(rows) != 1 {
		t.Fatalf("stored conversation %s: %+v %v", id, rows, err)
	}
	return rows[0]
}

func (f *fixture) storeChannel(t *testing.T, id, name string, member bool) {
	t.Helper()
	if err := f.db.Slack().PutConversations(context.Background(), []store.ConversationRow{
		{ID: id, Team: team, Name: name, Kind: string(dslack.KindChannel), IsMember: member}}); err != nil {
		t.Fatal(err)
	}
}

func TestADraftPostsInAChannelJoinedAfterItWasStored(t *testing.T) {
	ps := newPubSlack(t)
	ps.f.storeChannel(t, pubConv, "general", false)
	pub, err := ps.f.p.publisher()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := draft.Draft{Unit: dslack.ThreadUnit(team, pubConv, pubParent), Kind: draft.Reply, Delivery: draft.Message, Text: "hi", Target: pubConv}
	if err := pub.Validate(ctx, d); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	if c := ps.f.storedChannel(t, pubConv); !c.IsMember || c.Name != "general" || c.Team != team || !c.UpdatedAt.Equal(ps.f.now) {
		t.Fatalf("stored %+v, want the membership Slack gave", c)
	}
	if _, err := pub.Publish(ctx, d); err != nil {
		t.Fatalf("Publish = %v", err)
	}
	if posts, asked := len(ps.calls("chat.postMessage")), len(ps.calls("conversations.info")); posts != 1 || asked != 1 {
		t.Fatalf("%d posts and %d conversations.info, want 1 and 1", posts, asked)
	}
}

func TestADraftInAChannelLeftAfterItWasStoredSaysSo(t *testing.T) {
	ps := newPubSlack(t)
	ps.f.storeChannel(t, pubOutside, "elsewhere", true)
	ps.f.api.Handle("chat.postMessage", func(url.Values) any { return map[string]any{"ok": false, "error": "not_in_channel"} })
	pub, err := ps.f.p.publisher()
	if err != nil {
		t.Fatal(err)
	}
	d := draft.Draft{Unit: dslack.ThreadUnit(team, pubOutside, pubParent), Kind: draft.Reply, Delivery: draft.Message, Text: "hi", Target: pubOutside}
	_, err = pub.Publish(context.Background(), d)
	if !errors.Is(err, send.ErrCannotPost) || !strings.Contains(err.Error(), "not a member of #elsewhere") {
		t.Fatalf("Publish = %v, want ErrCannotPost naming the membership", err)
	}
	if ps.f.storedChannel(t, pubOutside).IsMember {
		t.Fatal("the store still says the user is a member")
	}
}

func TestTheStreamStoresTheViewersOwnJoinsAndLeaves(t *testing.T) {
	f := newFixture(t)
	f.login(t)
	f.storeChannel(t, chan1, "general", false)
	ctx := context.Background()
	step := func(id, user, subtype string, want bool) {
		t.Helper()
		f.p.events.handle(ctx, socketEnvelope(id, 0, event(id, evMsg(chan1, "channel", user, ts(1), "", "subtype", subtype))))
		if got := f.storedChannel(t, chan1); got.IsMember != want || got.Name != "general" {
			t.Fatalf("after %s of %s: %+v, want member %v", subtype, user, got, want)
		}
	}
	step("Ev1", other, "channel_join", false)
	step("Ev2", me, "channel_join", true)
	step("Ev3", other, "channel_leave", true)
	step("Ev4", me, "channel_leave", false)
	step("Ev5", me, "group_join", true)
	step("Ev6", me, "group_leave", false)

	f.p.events.handle(ctx, socketEnvelope("Ev7", 0, event("Ev7", evMsg("C0000000099", "channel", me, ts(1), "", "subtype", "channel_join"))))
	if rows, err := f.db.Slack().Conversations(ctx, []string{"C0000000099"}); err != nil || len(rows) != 0 {
		t.Fatalf("a join of a channel the store does not hold: %+v %v", rows, err)
	}
	if n := len(f.api.Calls("conversations.info")); n != 0 {
		t.Fatalf("conversations.info %d calls", n)
	}
}
