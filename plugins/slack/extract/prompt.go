package extract

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	src "github.com/wloophq/wloop/pkg/plugin/source"
	slack "github.com/wloophq/wloop/plugins/slack/domain"
	"github.com/wloophq/wloop/plugins/slack/items"
	"github.com/wloophq/wloop/plugins/slack/jsonschema"
)

// MaxPromptWords caps the extraction prompt's template, counted as space-separated words.
const MaxPromptWords = 6200

// PromptFile, BriefSchemaFile and CitedFile are the extraction's prompt, its brief's schema and the block
// that holds the cited items, {{ITEMS}}, in the plugin's profile layer. Untrusted text is defused only of the
// block's lines that start with --, as written.
const (
	PromptFile      = "prompts/slack-extraction.md"
	BriefSchemaFile = "prompts/slack-brief.schema.json"
	CitedFile       = "prompts/slack-cited.md"
)

const citedItems = "{{ITEMS}}"

// SystemEnd splits the extraction prompt's template: the part before it is the call's system part, which the
// agent's prompt cache keeps across calls, and the part after it the call's message.
const SystemEnd = src.SystemEnd

// SplitTemplate is t's system part and its message, each trimmed; a template without SystemEnd is all message.
func SplitTemplate(t string) (system, message string) {
	before, after, ok := strings.Cut(t, SystemEnd)
	if !ok {
		return "", t
	}
	return strings.TrimSpace(before), strings.TrimSpace(after)
}

// callPlaceholders are the placeholders each call fills differently, which only the message may hold: in the
// system part they would break the agent's prompt cache and put a conversation's text on its command line.
var callPlaceholders = []string{"{{NOW}}", "{{LEDGER}}", "{{CITED}}", "{{VOCABULARY}}", "{{CONTEXTS}}", "{{CONVERSATION}}"}

// CheckSplit refuses a template that holds SystemEnd more than once, or a placeholder of one call's text above it.
func CheckSplit(t string) error {
	if n := strings.Count(t, SystemEnd); n > 1 {
		return fmt.Errorf("extract: %s holds %s %d times, want at most once", PromptFile, SystemEnd, n)
	}
	system, _ := SplitTemplate(t)
	for _, p := range callPlaceholders {
		if strings.Contains(system, p) {
			return fmt.Errorf("extract: %s holds %s above %s, where only what every call shares goes", PromptFile, p, SystemEnd)
		}
	}
	return nil
}

//go:embed schema.json
var answerSchemaJSON string

// Prompts are the extraction's prompt and brief schema as the profile
// holds them, and the schema an extraction answers to: the brief's schema
// under the conversation's brief and each segment's.
type Prompts struct {
	template, brief string
	cited           string
	// citedMarkers are the lines of cited that start with dashes, which no untrusted text may repeat.
	citedMarkers []string
	schemaJSON   string
	schema       *jsonschema.Schema

	mu       sync.Mutex
	composed map[string]composedSchema
}

// NewPrompts are the prompts of template, briefSchema and cited, the block of the cited items, which holds
// {{ITEMS}} once.
func NewPrompts(template, briefSchema, cited string) (*Prompts, error) {
	if strings.Count(cited, citedItems) != 1 {
		return nil, fmt.Errorf("extract: %s must hold %s once", CitedFile, citedItems)
	}
	if err := CheckSplit(template); err != nil {
		return nil, err
	}
	out, s, err := compose(answerSchemaJSON, briefSchema)
	if err != nil {
		return nil, err
	}
	p := &Prompts{template: template, brief: briefSchema, cited: strings.TrimRight(cited, "\n"), schemaJSON: out, schema: s, composed: map[string]composedSchema{}}
	for line := range strings.SplitSeq(cited, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "--") {
			p.citedMarkers = append(p.citedMarkers, line)
		}
	}
	return p, nil
}

// neutral is untrusted text s with the dashes of any marker look-alike split, the cited block's own markers
// included, so it reads as no marker.
func (p *Prompts) neutral(s string) string {
	s = markerLike.ReplaceAllString(s, "- -$1")
	if p != nil {
		for _, m := range p.citedMarkers {
			s = strings.ReplaceAll(s, m, "- -"+strings.TrimLeft(m, "-"))
		}
	}
	return s
}

// LoadPrompts reads the prompts through read, the plugin's profile layer.
func LoadPrompts(ctx context.Context, read func(ctx context.Context, path string) ([]byte, error)) (*Prompts, error) {
	tmpl, err := read(ctx, PromptFile)
	if err != nil {
		return nil, fmt.Errorf("extract: %s: %w", PromptFile, err)
	}
	brief, err := read(ctx, BriefSchemaFile)
	if err != nil {
		return nil, fmt.Errorf("extract: %s: %w", BriefSchemaFile, err)
	}
	cited, err := read(ctx, CitedFile)
	if err != nil {
		return nil, fmt.Errorf("extract: %s: %w", CitedFile, err)
	}
	return NewPrompts(string(tmpl), string(brief), string(cited))
}

// Schema is the schema an extraction answers to, without the brief
// intent's extra fields.
func (p *Prompts) Schema() string { return p.schemaJSON }

var errNoPrompts = errors.New("extract: no prompts")

// Prompt fills the extraction prompt for in: its system part and its message, as SplitTemplate splits the
// template. Each placeholder is replaced once, so text in the conversation that looks like a placeholder, or
// like SystemEnd, stays as written.
func Prompt(in Input) (system, message string, err error) {
	if in.Prompts == nil {
		return "", "", errNoPrompts
	}
	if in.Viewer.ID == "" {
		return "", "", fmt.Errorf("extract: no viewer")
	}
	lang := in.Language
	if lang == "" {
		lang = "English"
	}
	name := in.Viewer.Name
	if name == "" {
		name = in.Viewer.ID
	}
	r := strings.NewReplacer(
		"{{VIEWER_ID}}", in.Viewer.ID,
		"{{VIEWER_NAME}}", name,
		"{{NOW}}", in.Now.In(zone(in)).Format("2006-01-02 15:04 MST (Monday)"),
		"{{LANGUAGE}}", lang,
		"{{LEDGER}}", renderLedger(in),
		"{{CITED}}", in.Prompts.renderCited(in.Cited),
		"{{CONTEXTS}}", renderContexts(in.Contexts),
		"{{VOCABULARY}}", VocabularyOf(in.Vocabulary),
		"{{CONVERSATION}}", Render(in),
	)
	system, message = SplitTemplate(in.Prompts.template)
	return r.Replace(system), r.Replace(message), nil
}

// VocabularyOf is the vocabulary line of the prompt.
func VocabularyOf(v string) string {
	if strings.TrimSpace(v) == "" {
		return "(none yet)"
	}
	return strings.TrimSpace(v)
}

func renderContexts(cs []string) string {
	if len(cs) == 0 {
		return "(no context is offered: leave `place.context` empty)"
	}
	return "- " + strings.Join(cs, "\n- ")
}

func renderLedger(in Input) string {
	var b strings.Builder
	if in.Brief != "" {
		fmt.Fprintf(&b, "Previous brief: %s\n\n", GoalOf(in.Brief))
	}
	if len(in.Ledger) == 0 {
		b.WriteString("(no items yet)")
		return b.String()
	}
	for _, it := range in.Ledger {
		state := string(it.State)
		if it.Resolution != "" {
			state += ": " + string(it.Resolution)
		}
		flags := ""
		if it.Confirmed {
			flags = ", confirmed"
		}
		fmt.Fprintf(&b, "%s (%s, %s%s) %s\n", it.ID, state, it.Kind, flags, it.Summary)
		fmt.Fprintf(&b, "  requester: %s; assignees: %s; basis: %s; waiting on: %s\n",
			person(it.Requester), people(it.Assignees), it.Basis, people(it.WaitingOn))
		fmt.Fprintf(&b, "  origin: %s; confidence: %s", tsOfRef(it.Origin.Ref), it.Confidence)
		if isDeadline(it.Deadline) {
			fmt.Fprintf(&b, "; deadline: %s", it.Deadline)
		}
		if it.Evidence.Anchor.Ref != "" {
			fmt.Fprintf(&b, "; evidence: %s %s", it.Evidence.Kind, tsOfRef(it.Evidence.Anchor.Ref))
		}
		b.WriteString("\n")
		if it.Ambiguity != "" {
			fmt.Fprintf(&b, "  ambiguity: %s\n", it.Ambiguity)
		}
		if c := contextOf(it); c != "" {
			fmt.Fprintf(&b, "  context: %s\n", c)
		}
		for _, o := range it.Options {
			fmt.Fprintf(&b, "  option: %s (backed by %s)\n", o.Label, people(o.ArguedBy))
		}
		if len(it.URLs) > 0 {
			fmt.Fprintf(&b, "  links: %s\n", strings.Join(it.URLs, " "))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// contextOf is it's context as the ledger renders it: a deadline the host cannot read, written before the
// extraction asked for a date, joins it, so the answer keeps its text in context.
func contextOf(it items.Item) string {
	c := oneLine(it.Context)
	if it.Deadline == "" || isDeadline(it.Deadline) {
		return c
	}
	d := "deadline " + oneLine(it.Deadline)
	if c == "" {
		return d
	}
	return c + "; " + d
}

// isDeadline says whether s is a deadline the host reads into a task's due: YYYY-MM-DD, or an RFC 3339 instant.
func isDeadline(s string) bool {
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return true
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func (p *Prompts) renderCited(cited []items.Item) string {
	if len(cited) == 0 {
		return ""
	}
	var b strings.Builder
	for _, it := range cited {
		line := fmt.Sprintf("%s (%s, %s) %s\n  conversation: %s; requester: %s; assignees: %s\n",
			it.ID, it.State, it.Kind, oneLine(it.Summary), oneLine(cmp.Or(it.Origin.Permalink, it.Origin.Ref)),
			oneLine(person(it.Requester)), oneLine(people(it.Assignees)))
		b.WriteString(p.neutral(line))
	}
	return strings.Replace(p.cited, citedItems, strings.TrimRight(b.String(), "\n"), 1)
}

// person renders p as the conversation renders them: a user as a mention, a user group as
// a subteam mention, a team or role by its name.
func person(p items.Person) string {
	if p.Key == "" {
		return "nobody"
	}
	if id, ok := strings.CutPrefix(p.Key, slack.UserKey("")); ok {
		if p.Name == "" || p.Name == id {
			return "<@" + id + ">"
		}
		return "<@" + id + "|" + p.Name + ">"
	}
	name := strings.TrimPrefix(p.Key, slack.GroupKey(""))
	if !slack.IsGroupID(name) {
		return cmp.Or(p.Name, name)
	}
	if p.Name == "" || p.Name == slack.UnknownGroup {
		return "<!subteam^" + name + ">"
	}
	return "<!subteam^" + name + "|" + p.Name + ">"
}

func people(ps []items.Person) string {
	if len(ps) == 0 {
		return "nobody"
	}
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = person(p)
	}
	return strings.Join(out, ", ")
}

func tsOfRef(ref string) string {
	if i := strings.LastIndexByte(ref, '/'); i >= 0 {
		return "ts=" + ref[i+1:]
	}
	return ref
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
