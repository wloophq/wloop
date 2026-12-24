package send

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	slack "github.com/wloophq/wloop/plugins/slack/slackapi"
)

// Message names one Slack message: by its ref, "<conversation>/<ts>", or by
// its permalink. ThreadTS is the thread it is in when the name says so (a
// permalink's thread_ts); a ref never does.
type Message struct{ Conversation, TS, ThreadTS string }

// Ref is the message's ref, "<conversation>/<ts>".
func (m Message) Ref() string { return Ref(m.Conversation, m.TS) }

// Ref is the ref of the message at ts in conversation.
func Ref(conversation, ts string) string { return conversation + "/" + ts }

var (
	refRE           = regexp.MustCompile(`^([CGD][A-Z0-9]+)/(\d{10}\.\d{6})$`)
	permalinkPathRE = regexp.MustCompile(`^/archives/([CGD][A-Z0-9]+)/p(\d{10})(\d{6})/?$`)
	tsRE            = regexp.MustCompile(`^\d{10}\.\d{6}$`)
)

// ParseMessage reads s as a message ref or a message permalink.
func ParseMessage(s string) (Message, bool) {
	s = strings.TrimSpace(s)
	if m := refRE.FindStringSubmatch(s); m != nil {
		return Message{Conversation: m[1], TS: m[2]}, true
	}
	return parsePermalink(s)
}

// IsMessage says whether s names one message: a ref or a permalink.
func IsMessage(s string) bool {
	_, ok := ParseMessage(s)
	return ok
}

// IsPermalink says whether s is a Slack message permalink.
func IsPermalink(s string) bool {
	_, ok := parsePermalink(strings.TrimSpace(s))
	return ok
}

func parsePermalink(s string) (Message, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return Message{}, false
	}
	if host := strings.ToLower(u.Hostname()); host != "slack.com" && !strings.HasSuffix(host, ".slack.com") {
		return Message{}, false
	}
	m := permalinkPathRE.FindStringSubmatch(u.Path)
	if m == nil {
		return Message{}, false
	}
	msg := Message{Conversation: m[1], TS: m[2] + "." + m[3]}
	if t := u.Query().Get("thread_ts"); tsRE.MatchString(t) {
		msg.ThreadTS = t
	}
	return msg, true
}

// Stored finds the message at ts in conversation as the store holds it; ok
// is false when the store holds none, or cannot say which thread it is in.
type Stored func(ctx context.Context, conversation, ts string) (m StoredMessage, ok bool)

// StoredMessage is what placing a message needs of its stored copy. ThreadTS
// is "" or TS for a message that starts no thread or is its parent.
type StoredMessage struct{ TS, ThreadTS, Text, Permalink string }

// Known finds conversation id as the store holds it; ok is false when the
// store holds none, or not enough to place a post in it.
type Known func(ctx context.Context, id string) (c KnownConversation, ok bool)

// KnownConversation is what placing a post needs of a conversation's stored
// copy. Kind is "channel", "private", "im" or "mpim"; DMUserName is the other
// party's handle of an im, "" when the store holds none.
type KnownConversation struct {
	ID, Name, Kind, DMUser, DMUserName string
	IsMember, Archived                 bool
}

// resolved is c as a post is placed in it; an error is what the stored copy says, for Slack to confirm.
func (c KnownConversation) resolved() (Resolved, error) {
	if c.Archived {
		return Resolved{}, fmt.Errorf("%w: %s is archived", ErrCannotPost, c.ID)
	}
	res := Resolved{Channel: c.ID}
	switch c.Kind {
	case "im":
		res.DMUser, res.Kind = c.DMUser, "im"
		res.Conversation = "@" + cmp.Or(c.DMUserName, c.DMUser)
	case "mpim":
		res.Conversation, res.Kind = "group DM", "mpim"
	default:
		if !c.IsMember {
			return Resolved{}, fmt.Errorf("%w: not a member of #%s (%s)", ErrCannotPost, c.Name, c.ID)
		}
		res.Conversation = "#" + c.Name
	}
	return res, nil
}

func (c KnownConversation) info() slack.ConversationInfo {
	return slack.ConversationInfo{ID: c.ID, Name: c.Name, IsIM: c.Kind == "im", IsMPIM: c.Kind == "mpim", IsPrivate: c.Kind == "private",
		IsArchived: c.Archived, IsMember: c.IsMember, User: c.DMUser}
}

// InThread is m with the thread the store holds it in, its own TS when it is
// in none; m as named when its name says the thread or the store does not.
func (s Stored) InThread(ctx context.Context, m Message) Message {
	if m.ThreadTS != "" || s == nil {
		return m
	}
	if got, ok := s(ctx, m.Conversation, m.TS); ok {
		m.ThreadTS = cmp.Or(got.ThreadTS, got.TS)
	}
	return m
}

// thread is the parent of the thread m is in, m itself when it is in none:
// read from the store, else from Slack.
func (s *Service) thread(ctx context.Context, m Message) (wireMessage, error) {
	at := m.TS
	if m.ThreadTS != "" {
		at = m.ThreadTS
	}
	if s.Stored != nil {
		for range 2 {
			got, ok := s.Stored(ctx, m.Conversation, at)
			if !ok {
				break
			}
			if got.ThreadTS == "" || got.ThreadTS == got.TS {
				return wireMessage{TS: got.TS, Text: got.Text}, nil
			}
			at = got.ThreadTS
		}
	}
	msg, err := s.firstMessage(ctx, m.Conversation, at)
	if err != nil {
		return wireMessage{}, err
	}
	if msg.ThreadTS != "" && msg.ThreadTS != msg.TS {
		return s.firstMessage(ctx, m.Conversation, msg.ThreadTS)
	}
	return msg, nil
}

// Permalink is the permalink of the message at ts in channel: the stored
// one, else Slack's; "" when Slack gives none.
func (s *Service) Permalink(ctx context.Context, channel, ts string) string {
	if s.Stored != nil {
		if got, ok := s.Stored(ctx, channel, ts); ok && got.Permalink != "" {
			return got.Permalink
		}
	}
	link, err := s.Client.Permalink(ctx, channel, ts)
	if err != nil {
		if s.Log != nil {
			s.Log("slack_permalink channel=%s ts=%s error=%v", channel, ts, err)
		}
		return ""
	}
	return link
}
