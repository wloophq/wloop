package slack

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	src "github.com/wloophq/wloop/pkg/plugin/source"

	"github.com/wloophq/wloop/plugins/slack/auth"
	dslack "github.com/wloophq/wloop/plugins/slack/domain"
	"github.com/wloophq/wloop/plugins/slack/draft"
	"github.com/wloophq/wloop/plugins/slack/items"
	"github.com/wloophq/wloop/plugins/slack/send"
	slackapi "github.com/wloophq/wloop/plugins/slack/slackapi"
	"github.com/wloophq/wloop/plugins/slack/store"
	"github.com/wloophq/wloop/plugins/slack/unit"
)

const (
	// verifySkew widens Verify's window: Slack's clock stamps the ts.
	verifySkew     = 30 * time.Second
	verifyPages    = 10
	reactionsScope = "reactions:write"
)

// Publisher posts Slack drafts as the user: messages through send's
// resolution and post allowlist, reactions with reactions.add and
// reactions.remove, edits and deletions of the user's own messages with
// chat.update and chat.delete.
type Publisher struct {
	Send *send.Service
	// Token is the stored user token: its user and granted scopes.
	Token    func() (auth.Token, error)
	Segments interface {
		Range(ctx context.Context, u unit.Unit) (conv, fromTS, toTS string, err error)
	}
	// People are the persons the unit's items name, for mentions of other providers.
	People func(ctx context.Context, u unit.Unit) ([]items.Person, error)
	// Items are the unit's items, whose anchors place a draft on a DM segment.
	Items func(ctx context.Context, u unit.Unit) ([]items.Item, error)
	// Profile reads a file of the plugin's profile layer, DraftsFile among them.
	Profile func(ctx context.Context, path string) ([]byte, error)
	Now     func() time.Time
	Log     func(format string, args ...any)
}

// plan is where and what a draft posts.
type plan struct {
	res      send.Resolved
	delivery draft.Delivery
	text     string // mrkdwn; messages and edits
	reaction string // reactions only
	at       string // reactions, edits and deletions: the message they change
	message  string // edits and deletions: the target naming that message
}

func (pl plan) where() string {
	if pl.res.Parent != "" {
		return fmt.Sprintf("%s in the thread %q", pl.res.Conversation, pl.res.Parent)
	}
	return pl.res.Conversation
}

// Validate refuses, without posting, a draft Slack would not take.
func (p *Publisher) Validate(ctx context.Context, d draft.Draft) error {
	_, err := p.prepare(ctx, d)
	return err
}

// Where names the conversation d would post to, or, for an edit or a
// deletion, the conversation of the message it changes.
func (p *Publisher) Where(ctx context.Context, d draft.Draft) (string, error) {
	if d.Delivery.ChangesAMessage() {
		if p.Send == nil || p.Send.Client == nil {
			return "", send.ErrNotLoggedIn
		}
		no := false
		res, err := p.Send.Resolve(ctx, send.Request{Target: d.Target, Thread: &no, Source: "draft"})
		return res.Conversation, err
	}
	pl, err := p.prepare(ctx, d)
	if err != nil {
		return "", err
	}
	return pl.where(), nil
}

func (p *Publisher) prepare(ctx context.Context, d draft.Draft) (plan, error) {
	k, err := dslack.ParseUnit(d.Unit)
	if err != nil && strings.TrimSpace(d.Target) == "" {
		return plan{}, fmt.Errorf("a draft on %s, which is not a Slack unit, needs a target to post to", d.Unit)
	}
	if p.Send == nil || p.Send.Client == nil {
		return plan{}, send.ErrNotLoggedIn
	}
	pl := plan{delivery: d.Delivery}
	switch {
	case d.Delivery.Emoji():
		if pl.reaction = strings.Trim(strings.TrimSpace(d.Reaction), ":"); pl.reaction == "" {
			return plan{}, errors.New("a reaction needs an emoji name")
		}
		if err := p.canReact(); err != nil {
			return plan{}, err
		}
	case d.Delivery == draft.DeleteDelivery:
	default:
		if pl.text, err = p.body(ctx, d); err != nil {
			return plan{}, err
		}
		if strings.TrimSpace(pl.text) == "" {
			return plan{}, errors.New("the message is empty")
		}
	}
	if d.Delivery.ChangesAMessage() {
		err = p.changed(ctx, d, &pl)
	} else {
		err = p.target(ctx, d, k, &pl)
	}
	if err != nil {
		return plan{}, err
	}
	if err := p.Send.Allowed(pl.res); err != nil {
		return plan{}, err
	}
	return pl, nil
}

// changed resolves the message an edit or a deletion changes, which only
// its target names.
func (p *Publisher) changed(ctx context.Context, d draft.Draft, pl *plan) error {
	t := strings.TrimSpace(d.Target)
	m, ok := send.ParseMessage(t)
	if !ok {
		return fmt.Errorf("an %s needs the message it changes as a message ref or permalink target, not %q", d.Delivery, t)
	}
	pl.at, pl.message = m.TS, t
	no := false
	return p.resolve(ctx, send.Request{Target: t, Thread: &no}, pl)
}

func (p *Publisher) canReact() error {
	if p.Token == nil {
		return send.ErrNotLoggedIn
	}
	tok, err := p.Token()
	if errors.Is(err, auth.ErrNotLoggedIn) {
		return fmt.Errorf("%w: %w", send.ErrNotLoggedIn, err)
	}
	if err != nil {
		return err
	}
	if !slices.Contains(tok.Scopes, reactionsScope) {
		return fmt.Errorf("the Slack token lacks the %s scope; run slack login again to grant it", reactionsScope)
	}
	return nil
}

var (
	personKeyRE   = regexp.MustCompile(`^@\{` + string(dslack.Provider) + `:(` + dslack.UserIDPattern + `)\}$`)
	unitPersonRE  = regexp.MustCompile(`^` + string(dslack.Provider) + `:(` + dslack.UserIDPattern + `)$`)
	conversationR = regexp.MustCompile(`^[CGD][A-Z0-9]{2,}$`)
)

// userOf is the user id a person target names, "" when it names none.
func userOf(target string) string {
	t := strings.TrimPrefix(target, "@")
	if dslack.IsUserID(t) {
		return t
	}
	for _, re := range []*regexp.Regexp{personKeyRE, unitPersonRE} {
		if m := re.FindStringSubmatch(target); m != nil {
			return m[1]
		}
	}
	return ""
}

// target resolves where d posts: its unit's thread when Target is "", else a
// message ref or permalink, a conversation or a person. A person's DM is opened only once the
// post allowlist holds them.
func (p *Publisher) target(ctx context.Context, d draft.Draft, k dslack.Key, pl *plan) error {
	t := strings.TrimSpace(d.Target)
	react := d.Delivery.Emoji()
	switch {
	case t == "" && k.Segment != "":
		return errors.New("a draft on a direct message segment needs a target; its placement is named when it is proposed")
	case t == "":
		if err := p.resolve(ctx, send.Request{Target: k.Conversation}, pl); err != nil {
			return err
		}
		pl.res.ThreadTS, pl.at = k.TS, k.TS
		return nil
	}
	if _, ts, _, err := parseMessage(t); err == nil {
		if react {
			no := false
			pl.at = ts
			return p.resolve(ctx, send.Request{Target: t, Thread: &no}, pl)
		}
		return p.resolve(ctx, send.Request{Target: t}, pl)
	}
	if react {
		return fmt.Errorf("a reaction needs a message ref or permalink target, not %q", t)
	}
	if conversationR.MatchString(t) || strings.HasPrefix(t, "#") {
		return p.resolve(ctx, send.Request{Target: t}, pl)
	}
	user := userOf(t)
	if len(p.Send.PostAllowlist) > 0 {
		switch {
		case user == "" && strings.HasPrefix(t, "@"):
			return fmt.Errorf("%w: name the person by user id or email, not %s, while plugins.slack.post_allowlist is set", send.ErrNotAllowed, t)
		case user == "" && strings.Contains(t, "@"):
			u, err := p.Send.Client.UserByEmail(ctx, t)
			if err != nil {
				return fmt.Errorf("looking up %s: %w", t, err)
			}
			user = u.ID
		}
		if user != "" && !slices.Contains(p.Send.PostAllowlist, user) {
			return fmt.Errorf("%w: the direct message with %s", send.ErrNotAllowed, user)
		}
	}
	if user != "" {
		t = user
	}
	return p.resolve(ctx, send.Request{Target: t}, pl)
}

// Takes says whether target names a place a draft posts to in Slack: a
// message permalink, a conversation or a person.
func (p *Publisher) Takes(target string) bool {
	t := strings.TrimSpace(target)
	if _, _, _, err := parseMessage(t); err == nil {
		return true
	}
	return conversationR.MatchString(t) || strings.HasPrefix(t, "#") || userOf(t) != "" ||
		strings.Contains(t, "@") && !strings.ContainsAny(t, " /")
}

// Place names where a draft with no target posts. A thread unit's draft posts
// in that thread (""). A DM segment has no thread of its own: a message
// answers the newest message its items anchor on, in that message's thread,
// which a top-level message starts; a reaction goes on the newest message an
// item started at, the counterpart's request. A message the user writes with
// no items goes to the conversation, as typing in the DM does.
//
// A message that replies in a thread keeps the broadcast its proposer asked
// for; asked none, it takes the one DraftsFile gives a reply the person
// writes, else the kind of conversation it is in.
func (p *Publisher) Place(ctx context.Context, d draft.Draft) (draft.Placed, error) {
	var out draft.Placed
	placed := d
	if strings.TrimSpace(d.Target) == "" {
		target, err := p.placeTarget(ctx, d)
		if err != nil {
			return draft.Placed{}, err
		}
		out.Target, placed.Target = target, target
	}
	b, err := p.broadcast(ctx, placed)
	out.Broadcast = b
	return out, err
}

func (p *Publisher) broadcast(ctx context.Context, d draft.Draft) (draft.Broadcast, error) {
	if d.Delivery != draft.Message {
		return draft.NoBroadcast, nil
	}
	if p.Send == nil || p.Send.Client == nil {
		return draft.NoBroadcast, send.ErrNotLoggedIn
	}
	k, err := dslack.ParseUnit(d.Unit)
	if err != nil && strings.TrimSpace(d.Target) == "" {
		return draft.NoBroadcast, nil
	}
	var pl plan
	if err := p.target(ctx, d, k, &pl); err != nil {
		return draft.NoBroadcast, err
	}
	switch {
	case pl.res.ThreadTS == "":
		return draft.NoBroadcast, nil
	case d.Broadcast == draft.BroadcastOn || d.Broadcast == draft.BroadcastOff:
		return d.Broadcast, nil
	}
	words, err := p.draftWords(ctx)
	if err != nil {
		return draft.NoBroadcast, err
	}
	on := words.Broadcast.Channel
	switch {
	case d.Origin.Kind == draft.OriginUser:
		on = words.Broadcast.User
	case pl.res.Kind == "im":
		on = words.Broadcast.IM
	case pl.res.Kind == "mpim":
		on = words.Broadcast.MPIM
	}
	if on {
		return draft.BroadcastOn, nil
	}
	return draft.BroadcastOff, nil
}

// DraftsFile is the plugin's profile file of draft defaults.
const DraftsFile = "drafts.toml"

type draftWords struct {
	Broadcast struct {
		IM      bool `toml:"im"`
		MPIM    bool `toml:"mpim"`
		Channel bool `toml:"channel"`
		User    bool `toml:"user"`
	} `toml:"broadcast"`
}

func (p *Publisher) draftWords(ctx context.Context) (draftWords, error) {
	var w draftWords
	if p.Profile == nil {
		return w, fmt.Errorf("the profile layer that holds %s cannot be read", DraftsFile)
	}
	raw, err := p.Profile(ctx, DraftsFile)
	if err != nil {
		return w, fmt.Errorf("reading %s: %w", DraftsFile, err)
	}
	dec := toml.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return w, fmt.Errorf("reading %s: %w", DraftsFile, err)
	}
	return w, nil
}

func (p *Publisher) placeTarget(ctx context.Context, d draft.Draft) (string, error) {
	k, err := dslack.ParseUnit(d.Unit)
	if err != nil || k.Segment == "" || d.Delivery.ChangesAMessage() {
		return "", nil
	}
	react := d.Delivery.Emoji()
	if len(d.Items) == 0 {
		switch {
		case d.Origin.Kind != draft.OriginUser:
			return "", errors.New("a draft on a direct message segment names neither a target nor items whose messages place it")
		case react:
			return "", errors.New("a reaction on a direct message needs the message it goes on, and the conversation alone names none")
		}
		return k.Conversation, nil
	}
	if p.Items == nil {
		return "", errors.New("the items of a direct message segment cannot be read to place its draft")
	}
	its, err := p.Items(ctx, d.Unit)
	if err != nil {
		return "", fmt.Errorf("reading the items of %s: %w", d.Unit, err)
	}
	newest := ""
	for _, it := range its {
		if !slices.Contains(d.Items, it.ID) {
			continue
		}
		anchors := anchorsOf(it)
		if react {
			anchors = []unit.Anchor{it.Origin}
		}
		for _, a := range anchors {
			m, ok := send.ParseMessage(a.Ref)
			if ok && m.Conversation == k.Conversation && dslack.CompareTS(m.TS, newest) > 0 {
				newest = m.TS
			}
		}
	}
	if newest == "" {
		return "", fmt.Errorf("none of the items %s names a message of the direct message to answer; give the draft a target", strings.Join(d.Items, ", "))
	}
	return conversationLink(k.Conversation, newest), nil
}

// anchorsOf are the anchors an item's evidence names: where it started, was
// assigned and every message of its trail.
func anchorsOf(it items.Item) []unit.Anchor {
	out := []unit.Anchor{it.Origin, it.AssignedAt, it.Evidence.Anchor}
	for _, e := range it.Trail {
		out = append(out, e.Anchor)
	}
	return out
}

func (p *Publisher) resolve(ctx context.Context, r send.Request, pl *plan) error {
	r.Source = "draft"
	res, err := p.Send.Resolve(ctx, r)
	if err != nil {
		return err
	}
	pl.res = res
	return nil
}

var (
	mentionRE = regexp.MustCompile(`@\{(group:[^{}\n]+|[^{}\s]+)\}`)
	// typedTokenRE are the mention, channel and special tokens a draft's text spells out itself; only
	// user mentions, typed or written @{slack:U...}, reach Slack as tokens.
	typedTokenRE     = regexp.MustCompile(`<[@#!][^<>]*>`)
	broadcastRE      = regexp.MustCompile(`^<!(?:channel|here|everyone|subteam\^)`)
	plainBroadcastRE = regexp.MustCompile(`(^|[^\w@])@(channel|here|everyone)\b`)
)

// Placeholders hold converted mentions while Mrkdwn converts the rest, so a
// person's name is never read as Markdown or as a Slack token.
const (
	holdOpen  = "\uE010"
	holdClose = "\uE011"
)

var (
	stripHolds = strings.NewReplacer(holdOpen, "", holdClose, "")
	holdRE     = regexp.MustCompile(holdOpen + `(\d+)` + holdClose)
	nameEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "@", "@\u2060")
)

// body is d's text as Slack takes it: Mrkdwn, a slack mention or a typed <@U...> as <@U...>,
// any other person by name, which pings nobody.
func (p *Publisher) body(ctx context.Context, d draft.Draft) (string, error) {
	var held []string
	hold := func(s string) string {
		held = append(held, s)
		return holdOpen + strconv.Itoa(len(held)-1) + holdClose
	}
	var names map[string]string
	var errs []error
	text := send.TypedMentions(stripHolds.Replace(d.Text), func(user string) string { return hold("<@" + user + ">") })
	text = typedTokenRE.ReplaceAllStringFunc(text, func(m string) string {
		if broadcastRE.MatchString(m) {
			errs = append(errs, fmt.Errorf("%s is a broadcast mention; drafts never ping a channel or a group", m))
			return m
		}
		return hold(nameEscape.Replace(m))
	})
	text = plainBroadcastRE.ReplaceAllString(text, "${1}@\u2060${2}")
	text = mentionRE.ReplaceAllStringFunc(text, func(m string) string {
		key := m[2 : len(m)-1]
		provider, id, ok := strings.Cut(key, ":")
		switch {
		case !ok || id == "":
			errs = append(errs, fmt.Errorf("mention %s is not @{<provider>:<id>}", m))
			return m
		case provider == string(dslack.Provider):
			if !dslack.IsUserID(id) {
				errs = append(errs, fmt.Errorf("mention %s names no Slack user id", m))
				return m
			}
			return hold("<@" + id + ">")
		}
		if names == nil {
			var err error
			if names, err = p.names(ctx, d.Unit); err != nil {
				errs = append(errs, err)
				return m
			}
		}
		if n, ok := names[key]; ok {
			return hold(nameEscape.Replace(n))
		}
		if provider == "group" {
			return hold(nameEscape.Replace(id))
		}
		errs = append(errs, fmt.Errorf("mention %s names nobody the unit's items know", m))
		return m
	})
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	converted := send.Mrkdwn(text)
	if err := liveTokens(converted); err != nil {
		return "", err
	}
	return holdRE.ReplaceAllStringFunc(converted, func(m string) string {
		i, err := strconv.Atoi(holdRE.FindStringSubmatch(m)[1])
		if err != nil || i >= len(held) {
			return ""
		}
		return held[i]
	}), nil
}

// liveTokens refuses converted text that holds a Slack mention, channel or
// special token: the only ones a draft posts are the held mentions body converts.
func liveTokens(converted string) error {
	if m := typedTokenRE.FindAllString(converted, 3); len(m) > 0 {
		return fmt.Errorf("the converted text would post the Slack tokens %s; name people as @{slack:<user id>}", strings.Join(m, ", "))
	}
	return nil
}

func (p *Publisher) names(ctx context.Context, u unit.Unit) (map[string]string, error) {
	out := map[string]string{}
	if p.People == nil {
		return out, nil
	}
	people, err := p.People(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("reading the persons of %s: %w", u, err)
	}
	for _, x := range people {
		if x.Name == "" {
			continue
		}
		for _, k := range append([]string{x.Key}, x.Aliases...) {
			if _, ok := out[k]; !ok {
				out[k] = x.Name
			}
		}
	}
	return out, nil
}

// Publish posts d once. An error after the request may have reached Slack
// starts "may have been posted".
func (p *Publisher) Publish(ctx context.Context, d draft.Draft) (draft.Evidence, error) {
	pl, err := p.prepare(ctx, d)
	if err != nil {
		return draft.Evidence{}, err
	}
	c := p.Send.Client
	switch pl.delivery {
	case draft.Reaction, draft.Unreaction:
		call, unchanged := c.AddReaction, "already_reacted"
		if pl.delivery == draft.Unreaction {
			call, unchanged = c.RemoveReaction, "no_reaction"
		}
		if err := call(ctx, pl.res.Channel, pl.at, pl.reaction); err != nil && apiCode(err) != unchanged {
			return draft.Evidence{}, p.failed(ctx, pl, err)
		}
		p.logf("slack_draft_published draft=%d delivery=%s channel=%s ts=%s", d.ID, d.Delivery, pl.res.Channel, pl.at)
		return p.evidence(ctx, pl.res.Channel, pl.at, p.now()), nil
	case draft.EditDelivery, draft.DeleteDelivery:
		return p.change(ctx, d, pl)
	}
	posted, err := c.PostMessage(ctx, slackapi.PostArgs{Channel: pl.res.Channel, Text: pl.text, ThreadTS: pl.res.ThreadTS,
		Broadcast: pl.res.ThreadTS != "" && d.Broadcast == draft.BroadcastOn})
	if err != nil {
		return draft.Evidence{}, p.failed(ctx, pl, err)
	}
	if posted.TS == "" {
		return draft.Evidence{}, fmt.Errorf("%w to %s: Slack's answer names no message", src.ErrMayHavePosted, pl.where())
	}
	channel := cmp.Or(posted.Channel, pl.res.Channel)
	p.logf("slack_draft_published draft=%d delivery=%s channel=%s ts=%s", d.ID, d.Delivery, channel, posted.TS)
	return p.evidence(ctx, channel, posted.TS, postedAt(posted.TS, p.now())), nil
}

// change edits or deletes the user's message pl names, after reading that
// it is the user's.
func (p *Publisher) change(ctx context.Context, d draft.Draft, pl plan) (draft.Evidence, error) {
	if p.Token == nil {
		return draft.Evidence{}, send.ErrNotLoggedIn
	}
	tok, err := p.Token()
	if err != nil {
		return draft.Evidence{}, err
	}
	m, ok, err := p.Send.Read(ctx, pl.message)
	switch {
	case err != nil:
		return draft.Evidence{}, fmt.Errorf("reading the message %s: %w", pl.message, err)
	case !ok:
		return draft.Evidence{}, fmt.Errorf("%w: no message %s in %s", send.ErrCannotPost, pl.at, pl.res.Channel)
	case m.User != tok.User:
		return draft.Evidence{}, fmt.Errorf("%w: %s ts %s is not the user's; an %s changes only the user's own messages", send.ErrCannotPost,
			pl.res.Channel, pl.at, pl.delivery)
	}
	ev := p.evidence(ctx, pl.res.Channel, pl.at, p.now())
	if pl.delivery == draft.DeleteDelivery {
		err = p.Send.Client.DeleteMessage(ctx, pl.res.Channel, pl.at)
	} else {
		err = p.Send.Client.UpdateMessage(ctx, pl.res.Channel, pl.at, pl.text)
	}
	if err != nil {
		return draft.Evidence{}, p.failed(ctx, pl, err)
	}
	p.logf("slack_draft_published draft=%d delivery=%s channel=%s ts=%s", d.ID, d.Delivery, pl.res.Channel, pl.at)
	return ev, nil
}

// evidence names the message at ts in channel by its ref and permalink.
func (p *Publisher) evidence(ctx context.Context, channel, ts string, at time.Time) draft.Evidence {
	return draft.Evidence{Ref: send.Ref(channel, ts), Permalink: p.Send.Permalink(ctx, channel, ts), At: at}
}

func (p *Publisher) failed(ctx context.Context, pl plan, err error) error {
	err = p.Send.Refused(ctx, pl.res, err)
	if written(err) {
		return fmt.Errorf("%w to %s: %w", src.ErrMayHavePosted, pl.where(), err)
	}
	return fmt.Errorf("posting to %s: %w", pl.where(), err)
}

// Verify looks for d posted by the user at or after startedAt, minus the
// clock skew. A failed read says where to check.
func (p *Publisher) Verify(ctx context.Context, d draft.Draft, startedAt time.Time) (draft.Evidence, bool, error) {
	pl, err := p.prepare(ctx, unplacedAsPosted(d))
	if err != nil {
		return draft.Evidence{}, false, p.unsure(ctx, d, pl, err)
	}
	if p.Token == nil {
		return draft.Evidence{}, false, p.unsure(ctx, d, pl, send.ErrNotLoggedIn)
	}
	tok, err := p.Token()
	if err != nil {
		return draft.Evidence{}, false, p.unsure(ctx, d, pl, err)
	}
	switch pl.delivery {
	case draft.Reaction, draft.Unreaction:
		rs, err := p.Send.Client.Reactions(ctx, pl.res.Channel, pl.at)
		if err != nil {
			return draft.Evidence{}, false, p.unsure(ctx, d, pl, err)
		}
		mine := slices.ContainsFunc(rs, func(r slackapi.Reaction) bool { return r.Name == pl.reaction && slices.Contains(r.Users, tok.User) })
		if mine != (pl.delivery == draft.Reaction) {
			return draft.Evidence{}, false, nil
		}
		return p.evidence(ctx, pl.res.Channel, pl.at, p.now()), true, nil
	case draft.EditDelivery, draft.DeleteDelivery:
		m, ok, err := p.Send.Read(ctx, pl.message)
		if err != nil {
			return draft.Evidence{}, false, p.unsure(ctx, d, pl, err)
		}
		if pl.delivery == draft.DeleteDelivery {
			if ok {
				return draft.Evidence{}, false, nil
			}
			return draft.Evidence{Ref: send.Ref(pl.res.Channel, pl.at), At: p.now()}, true, nil
		}
		if !ok || m.User != tok.User || normalized(m.Text) != normalized(pl.text) {
			return draft.Evidence{}, false, nil
		}
		return p.evidence(ctx, pl.res.Channel, pl.at, p.now()), true, nil
	}
	oldest := slackTSOf(startedAt.Add(-verifySkew))
	want := normalized(pl.text)
	args := slackapi.PageArgs{Oldest: oldest, Limit: 200}
	for range verifyPages {
		var page slackapi.MessagesPage
		if pl.res.ThreadTS != "" {
			page, err = p.Send.Client.Replies(ctx, pl.res.Channel, pl.res.ThreadTS, args)
		} else {
			page, err = p.Send.Client.History(ctx, pl.res.Channel, args)
		}
		if err != nil {
			return draft.Evidence{}, false, p.unsure(ctx, d, pl, err)
		}
		for _, raw := range page.Messages {
			m, err := dslack.MessageFrom(raw)
			if err != nil {
				continue
			}
			if m.User == tok.User && dslack.CompareTS(m.TS, oldest) >= 0 && normalized(m.Text) == want {
				return p.evidence(ctx, pl.res.Channel, m.TS, postedAt(m.TS, p.now())), true, nil
			}
		}
		if page.NextCursor == "" {
			break
		}
		args.Cursor = page.NextCursor
	}
	return draft.Evidence{}, false, nil
}

// unplacedAsPosted is d with the conversation as its target when it is a
// segment message sending with none: only a version that published such a
// draft at the conversation's top level, before placement, left it so.
func unplacedAsPosted(d draft.Draft) draft.Draft {
	if strings.TrimSpace(d.Target) != "" || d.Delivery.Emoji() || d.Delivery.ChangesAMessage() {
		return d
	}
	if k, err := dslack.ParseUnit(d.Unit); err == nil && k.Segment != "" {
		d.Target = k.Conversation
	}
	return d
}

// unsure is Verify's error when it cannot tell: it names where to look.
func (p *Publisher) unsure(ctx context.Context, d draft.Draft, pl plan, err error) error {
	channel, ts := pl.res.Channel, pl.res.ThreadTS
	if channel == "" {
		if k, kerr := dslack.ParseUnit(d.Unit); kerr == nil {
			channel, ts = k.Conversation, k.TS
			if k.Segment != "" && p.Segments != nil {
				if conv, _, _, rerr := p.Segments.Range(ctx, d.Unit); rerr == nil {
					channel, ts = conv, ""
				}
			}
		}
	}
	return fmt.Errorf("%w; check %s (%w)", src.ErrMayHavePosted, conversationLink(channel, ts), err)
}

func conversationLink(channel, ts string) string {
	if channel == "" {
		return "the conversation in Slack"
	}
	link := "https://slack.com/archives/" + channel
	if ts != "" {
		link += "/p" + strings.ReplaceAll(ts, ".", "")
	}
	return link
}

var (
	refTokenRE  = regexp.MustCompile(`<([@#!][^<>|\s]+)\|[^<>]*>`)
	linkTokenRE = regexp.MustCompile(`<((?:https?|mailto):[^<>|\s]+)(?:\|([^<>]*))?>`)
	spaceRE     = regexp.MustCompile(`\s+`)
	unescape    = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&", "\u2060", "")
)

// normalized is text as Verify compares it: labeled mentions bare, a link
// whose label is its URL as that label, entities decoded,
// word joiners dropped, whitespace collapsed.
func normalized(text string) string {
	text = refTokenRE.ReplaceAllString(text, "<$1>")
	text = linkTokenRE.ReplaceAllStringFunc(text, func(m string) string {
		parts := linkTokenRE.FindStringSubmatch(m)
		target, label := parts[1], parts[2]
		bare := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(target, "mailto:"), "https://"), "http://")
		switch label {
		case "":
			return strings.TrimPrefix(target, "mailto:")
		case target, bare:
			return label
		}
		return m
	})
	return strings.TrimSpace(spaceRE.ReplaceAllString(unescape.Replace(text), " "))
}

// written says whether a failed call may have reached Slack: anything but
// Slack's refusal, an HTTP 4xx, a failure to connect or one before the request left.
func written(err error) bool {
	var api *slackapi.APIError
	var ue *url.Error
	msg := err.Error()
	switch {
	case errors.As(err, &api), strings.Contains(msg, ": token: "):
		return false
	case strings.Contains(msg, ": read the response: "):
		return true
	case errors.As(err, &ue):
		var dns *net.DNSError
		var op *net.OpError
		switch {
		case errors.As(err, &dns):
			return false
		case errors.As(err, &op):
			return op.Op != "dial" && op.Op != "proxyconnect"
		}
		return true
	case errors.Is(err, auth.ErrNotLoggedIn) || errors.Is(err, send.ErrNotLoggedIn) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return false
	}
	if m := httpStatusRE.FindStringSubmatch(msg); m != nil {
		return m[1][0] != '4'
	}
	return true
}

var httpStatusRE = regexp.MustCompile(`: HTTP (\d{3})$`)

func apiCode(err error) string {
	var api *slackapi.APIError
	if errors.As(err, &api) {
		return api.Code
	}
	return ""
}

func slackTSOf(t time.Time) string {
	return fmt.Sprintf("%d.%06d", t.Unix(), t.Nanosecond()/1000)
}

func postedAt(ts string, fallback time.Time) time.Time {
	if t := tsTime(ts); !t.IsZero() {
		return t
	}
	return fallback
}

func (p *Publisher) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Publisher) logf(format string, args ...any) {
	if p.Log != nil {
		p.Log(format, args...)
	}
}

// PublisherOver publishes through s, with the segments db stores and the
// host's items of a unit, load.
func PublisherOver(db *store.DB, s *send.Service, token func() (auth.Token, error), load func(ctx context.Context, u unit.Unit) ([]items.Item, error),
	now func() time.Time, log func(string, ...any)) *Publisher {
	return &Publisher{Send: s, Token: token, Segments: Segments{Store: db.Segments()}, Now: now, Log: log, Items: load,
		People: func(ctx context.Context, u unit.Unit) ([]items.Person, error) {
			its, err := load(ctx, u)
			if err != nil {
				return nil, err
			}
			var out []items.Person
			for _, it := range its {
				out = append(append(append(out, it.Requester), it.Assignees...), it.WaitingOn...)
			}
			return out, nil
		}}
}

// Landed is the thread the post of d, a draft on a unit of another provider
// sent to a Slack target, started or replied in, read from its permalink.
func (p *Publisher) Landed(_ context.Context, d draft.Draft) (unit.Unit, bool, error) {
	conv, ts, threadTS, err := parseMessage(d.Evidence.Permalink)
	if err != nil || p.Token == nil {
		return unit.Unit{}, false, nil
	}
	tok, err := p.Token()
	if err != nil {
		return unit.Unit{}, false, err
	}
	return dslack.ThreadUnit(tok.Team, conv, cmp.Or(threadTS, ts)), true, nil
}

// Landing finds the tracked unit a post outside the outbox landed in.
type Landing struct {
	Facts    dslack.FactsReader
	Segments dslack.Segments
	// Messages finds the thread of a stored message; nil asks Slack.
	Messages send.Stored
}

// LandingOver reads the facts and segments the Slack module stores in db.
func LandingOver(db *store.DB, log func(string, ...any)) Landing {
	segs := Segments{Store: db.Segments()}
	return Landing{Facts: &Store{DB: db.Slack(), Segments: segs}, Segments: segs, Messages: StoredOver(db, log)}
}

// UnitOf is the unit of a post in team at ts in channel, in the thread
// threadTS ("" when none): the DM segment covering its anchor, or its channel
// thread when the facts store it. It reads only the store; false when untracked.
func (l Landing) UnitOf(ctx context.Context, team, channel, ts, threadTS string) (unit.Unit, bool, error) {
	anchor := cmp.Or(threadTS, ts)
	if channel == "" || anchor == "" {
		return unit.Unit{}, false, nil
	}
	c, err := l.Facts.Conversation(ctx, channel)
	if dm := err == nil && c.Kind.DM() || err != nil && strings.HasPrefix(channel, "D"); dm {
		units, err := l.Segments.UnitsFor(ctx, channel, anchor)
		if err != nil || len(units) == 0 {
			return unit.Unit{}, false, err
		}
		return units[0], true, nil
	}
	if team == "" {
		return unit.Unit{}, false, nil
	}
	u := dslack.ThreadUnit(team, channel, anchor)
	if _, err := l.Facts.Messages(ctx, u, "", 1); errors.Is(err, dslack.ErrUnknownUnit) {
		return unit.Unit{}, false, nil
	} else if err != nil {
		return unit.Unit{}, false, err
	}
	return u, true, nil
}

// publisher is the plugin's Publisher over its client and token store.
func (p *plugin) publisher() (*Publisher, error) {
	if p.src == nil || p.slack.Client == nil || p.slack.Tokens == nil {
		return nil, send.ErrNotLoggedIn
	}
	s := &send.Service{Client: p.slack.Client, Log: p.log, PostAllowlist: p.cfg.PostAllowlist, Stored: StoredOver(p.db, p.log), Known: KnownOver(p.db, p.log),
		Learn: LearnOver(p.db, p.now, p.log)}
	pub := PublisherOver(p.db, s, p.slack.Tokens.Load, p.host.Items, p.now, p.log)
	pub.Profile = p.host.Profile
	return pub, nil
}
