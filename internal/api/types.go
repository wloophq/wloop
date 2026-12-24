package api

import (
	"encoding/json"
	"time"

	"github.com/wloophq/wloop/internal/domain/card"
	"github.com/wloophq/wloop/internal/domain/items"
	"github.com/wloophq/wloop/internal/domain/record"
	"github.com/wloophq/wloop/internal/domain/unit"
)

// Kind is a row's provider-scoped situation; its labels come from
// CatalogResponse.Situations.
type Kind string

// Row is one unit's row: the generic part every surface reads, the served
// facet values, and the provider's payload, opaque to the core.
type Row struct {
	Unit unit.Unit `json:"unit"`
	// Link and Label are the server's presentation of the unit, such as
	// its pull request's URL and "owner/repo#12".
	Link    string              `json:"link"`
	Label   string              `json:"label"`
	Title   string              `json:"title"`
	Kind    Kind                `json:"kind"`
	Summary Summary             `json:"summary"`
	Views   []string            `json:"views"`
	Facets  map[string][]string `json:"facets"` // facet id -> values; Values[0] is the group and sort key
	// Actions are what the row offers now, in the order of the specs.
	Actions []ActionState `json:"actions"`
	// SpecsVersion is the version of GET /api/actions the actions follow.
	SpecsVersion string `json:"specs_version"`
	// Question is the open question or stop of the turn the situation
	// comes from.
	Question *QuestionView   `json:"question,omitempty"`
	Items    []RowItem       `json:"items,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
	// Search are the row's texts a filter's free words search beyond its title, label, link, kind, summary
	// and facet values, such as what its payload holds.
	Search []string `json:"search,omitempty"`
	// Stale says the row is its plugin's last report, which the plugin no
	// longer stands behind: it is down.
	Stale bool `json:"stale,omitempty"`
}

// Since is a client's position in the rows: the epoch and revision it last
// merged. The zero Since asks for every row.
type Since struct {
	Epoch string
	Rev   uint64
}

// Change says what moved: the units whose row changed or left since the
// previous change, or All when too much moved to list, and whether the
// health, the plan or the gates moved. A client reads again only what a
// change names. A "notify" change carries the notices a workflow raised
// for the user.
type Change struct {
	Type   string      `json:"type"` // "changed", "notify" or "window"
	Epoch  string      `json:"epoch"`
	Rev    uint64      `json:"rev"`
	Units  []unit.Unit `json:"units,omitempty"`
	All    bool        `json:"all,omitempty"`
	Health bool        `json:"health,omitempty"`
	// Plan says what GET /api/plan serves moved.
	Plan bool `json:"plan,omitempty"`
	// Gates says what GET /api/gates serves moved: a gate, or the draft, item, message or plan item one shows.
	Gates bool `json:"gates,omitempty"`
	// Turns says what GET /api/turns/live serves moved: any write to a turn's book (a turn's state, a record or an
	// answer), which can be a change the route does not show.
	Turns   bool     `json:"turns,omitempty"`
	Notices []Notice `json:"notices,omitempty"`
	// Counters are the Area "" counters, on every "changed" change after a note of what a view reads: the tasks,
	// their gates, wakes, drafts, records, links, placements or the profile.
	Counters *Counters `json:"counters,omitempty"`
	// Windows are window requests, in the order they came, sent only to the events client named WindowClient.
	Windows []WindowRequest `json:"windows,omitempty"`
}

// Notice is a notification a workflow's notify.self step raised; ID is
// unique per raise.
type Notice struct {
	ID       string    `json:"id"`
	Workflow string    `json:"workflow"`
	Unit     unit.Unit `json:"unit"`
	Label    string    `json:"label,omitempty"` // Unit as a person reads it
	Text     string    `json:"text"`
}

// RowsPage is a view's rows at Rev: every row when Full, else the rows that
// changed since the asked revision and the units that left the view.
type RowsPage struct {
	Epoch    string      `json:"epoch"`
	Rev      uint64      `json:"rev"`
	Full     bool        `json:"full"`
	Rows     []Row       `json:"rows"`
	Removed  []unit.Unit `json:"removed"`
	Counters *Counters   `json:"counters,omitempty"`
	// Loading are the plugins whose rows are not all here yet.
	Loading []Loading `json:"loading,omitempty"`
	// Catalog is the version of GET /api/catalog; a client holding another reads it again.
	Catalog string `json:"catalog,omitempty"`
}

// Loading is a plugin that has not yet imported its data and reported every
// unit since the daemon started, and why, in the plugin's words.
type Loading struct {
	Plugin string `json:"plugin"`
	Reason string `json:"reason"`
}

// RowFacts are a row's numbers for the backlog panels.
type RowFacts struct {
	CreatedAt    time.Time  `json:"created_at,omitzero"`
	ChangedFiles int        `json:"changed_files"`
	Checks       CheckFacts `json:"checks"`
	Turns        TurnFacts  `json:"turns"`
	// Next is sorted by At and holds only future instants.
	Next []Upcoming `json:"next,omitempty"`
}

type CheckFacts struct {
	State   string   `json:"state"`
	Failing []string `json:"failing,omitempty"`
}

// TurnFacts counts every turn of the pull request; Open is those sent,
// started or asked, and CostUSD counts an unreported cost as 0.
type TurnFacts struct {
	Count      int     `json:"count"`
	Open       int     `json:"open"`
	LastIntent string  `json:"last_intent,omitempty"`
	Tokens     int64   `json:"tokens"`
	CostUSD    float64 `json:"cost_usd"`
}

// Upcoming is a future instant of the row: What is gate, unmute or
// brief_retry.
type Upcoming struct {
	At   time.Time `json:"at"`
	What string    `json:"what"`
}

const (
	UpcomingGate       = "gate"
	UpcomingUnmute     = "unmute"
	UpcomingBriefRetry = "brief_retry"
)

// QuestionView is a turn that waits on the user: asked, failed or
// unrecorded, with its last record's question and outcome.
type QuestionView struct {
	RecordID  int64           `json:"record_id"`
	State     string          `json:"state"`
	Kind      string          `json:"kind"`
	Text      string          `json:"text"`
	Options   []record.Option `json:"options,omitempty"`
	Recommend string          `json:"recommend,omitempty"`
	Publishes bool            `json:"publishes,omitempty"`
	// Draft is the held draft a confirm's yes approves, at the rev the question pinned; nil for none. A row
	// does not carry the pinned drafts: a client sends a person to the question's card to see them.
	Draft       *record.DraftRef `json:"draft,omitempty"`
	Verdict     string           `json:"verdict,omitempty"`
	Blocking    int              `json:"blocking"`
	NonBlocking int              `json:"non_blocking"`
	LastMessage string           `json:"last_message,omitempty"`
	// Queued says the user's answer waits for the agent's busy session.
	Queued bool `json:"queued,omitempty"`
}

// Open says whether q still takes an answer from its options.
func (q *QuestionView) Open() bool { return q != nil && !q.Queued }

// AttentionAction ids are catalog ids, task:<verb> (task:<verb>:<mode> with
// the delegate's mode) for a task's verb, answer:option:<id>, answer:yes,
// answer:no and answer:text for the answer's choices, and reply:save and
// reply:send for a reply typed in the notification.
// The actions of an Inbox task's notification: Draft for me delegates it
// headless, Reply saves the typed text to the Outbox as a reply on its unit
// and Send reply sends it at once.
const (
	TaskActionPrefix    = "task:"
	AttentionDraftForMe = TaskActionPrefix + "delegate:headless"
	AttentionReply      = "reply:save"
	AttentionSendReply  = "reply:send"
)

type AttentionAction struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TextInput bool   `json:"text_input,omitempty"`
	// Placeholder and Button word a text input: the hint in its field and the button that sends it.
	Placeholder string `json:"placeholder,omitempty"`
	Button      string `json:"button,omitempty"`
	// Basis is the row state's basis the action was offered on.
	Basis string `json:"basis,omitempty"`
}

// Attention is a notification as the daemon decides it; ID is stable for as
// long as what it notifies lasts.
type Attention struct {
	ID       string            `json:"id"`
	Category string            `json:"category"`
	Title    string            `json:"title"`
	Subtitle string            `json:"subtitle"`
	Body     string            `json:"body"`
	Image    string            `json:"image,omitempty"`
	Actions  []AttentionAction `json:"actions"`
	// Daily is posted once a day: its id's token is the local day.
	Daily bool `json:"daily,omitempty"`
}

// TurnView is the pull request's newest turn with its records and answers.
type TurnView struct {
	Turn        Turn         `json:"turn"`
	Records     []TurnRecord `json:"records"`
	Answers     []TurnAnswer `json:"answers"`
	LastMessage string       `json:"last_message,omitempty"`
}

type Turn struct {
	Seq        int64     `json:"seq"`
	Intent     string    `json:"intent"`
	ID         string    `json:"id"`
	Trigger    string    `json:"trigger"`
	Guidance   string    `json:"guidance"`
	Head       string    `json:"head"`
	SentTo     string    `json:"sent_to"`
	Session    string    `json:"session"`
	State      string    `json:"state"`
	SentAt     time.Time `json:"sent_at"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	EndedAt    time.Time `json:"ended_at,omitzero"`
	ResumeOf   int64     `json:"resume_of,omitempty"`
	ReplacedBy int64     `json:"replaced_by,omitempty"`
	Before     string    `json:"before,omitempty"`
	// Agent is the agent that ran the turn, BriefRun the brief run its
	// instructions carried and AgentSession the agent session that started it.
	Agent        string `json:"agent,omitempty"`
	BriefRun     int64  `json:"brief_run,omitempty"`
	AgentSession string `json:"agent_session,omitempty"`
	// Runner is "" for a session turn; Workflow the workflow that started it;
	// Role the role its intent held.
	Runner   string `json:"runner,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Role     string `json:"role,omitempty"`
}

type TurnRecord struct {
	ID           int64         `json:"id"`
	TurnSeq      int64         `json:"turn_seq"`
	Session      string        `json:"session"`
	AgentSession string        `json:"agent_session"`
	Head         string        `json:"head"`
	Hash         string        `json:"hash"`
	At           time.Time     `json:"at"`
	Acked        bool          `json:"acked"`
	Record       record.Record `json:"record"`
}

type TurnAnswer struct {
	ID       int64     `json:"id"`
	TurnSeq  int64     `json:"turn_seq"`
	Text     string    `json:"text"`
	OptionID string    `json:"option_id,omitempty"`
	Yes      bool      `json:"yes"`
	No       bool      `json:"no,omitempty"`
	Source   string    `json:"source"`
	Route    string    `json:"route"`
	Session  string    `json:"session,omitempty"`
	At       time.Time `json:"at"`
	// BySession is the session an agent answered through for you, absent for your own answer.
	BySession string `json:"by_session,omitempty"`
	// Message is the Inbox message answered, 0 for none; Posted says the agent posted it. Gate is the gate the
	// answer resolved, 0 for one given with no gate open.
	Message int64 `json:"message_id,omitempty"`
	Gate    int64 `json:"gate_id,omitempty"`
	Posted  bool  `json:"posted,omitempty"`
	// NoticedAt is when the session was told of the answer, ReadAt when the agent read it; each absent until then.
	NoticedAt *time.Time `json:"noticed_at,omitempty"`
	ReadAt    *time.Time `json:"read_at,omitempty"`
}

type Detail struct {
	Row    Row        `json:"row"`
	Events []Event    `json:"events"`
	Brief  *BriefView `json:"brief,omitempty"`
	// ProfileChain names the review profile layers a round here reads.
	ProfileChain string    `json:"profile_chain"`
	Turn         *TurnView `json:"turn,omitempty"`
	// Card and Items are the unit card's (#unit-card).
	Card  *card.Snapshot `json:"card,omitempty"`
	Items []items.Item   `json:"items"`
	// ItemTies are how each of Items stands with the user's work, by item id.
	ItemTies map[string]ItemTie `json:"item_ties"`
	// SkippedWorkflows are the workflows skipped on the unit, through UnitSkip.
	SkippedWorkflows []string `json:"skipped_workflows"`
}

// ItemTie is whom an item waits on and the task that holds it; Task is empty when no task does.
type ItemTie struct {
	WaitsOn   []ItemPerson `json:"waits_on"`
	Task      string       `json:"task,omitempty"`
	TaskTitle string       `json:"task_title,omitempty"`
}

// ItemPerson is a person an item waits on; Me marks the user.
type ItemPerson struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Me   bool   `json:"me,omitempty"`
}

type Workspace struct {
	// Manager owns the workspace; ID is its id there.
	Manager     string   `json:"manager,omitempty"`
	ID          string   `json:"id"`
	DisplayName string   `json:"display_name"`
	Status      string   `json:"status"`
	IsReview    bool     `json:"is_review"`
	AgentStates []string `json:"agent_states"`
	Comment     string   `json:"comment"`
	// IsMain is the repository's main checkout on the pull request's branch,
	// which the loop never removes.
	IsMain bool `json:"is_main"`
}

// Override is what the user set on a unit; the zero Override leaves the
// wire.
type Override struct {
	Hold         bool   `json:"hold"`
	Adopted      bool   `json:"adopted"`
	Tracked      bool   `json:"tracked"`
	NextGuidance string `json:"next_guidance"`
}

type Event struct {
	Unit  unit.Unit `json:"unit"`
	Kind  string    `json:"kind"`
	Key   string    `json:"key"`
	Actor string    `json:"actor"`
	At    time.Time `json:"at"`
	Data  string    `json:"data"`
}

// IsZero reports an override that sets nothing.
func (o Override) IsZero() bool {
	return o == Override{}
}

type BriefSummary struct {
	Kind          string   `json:"kind"`
	Size          string   `json:"size"`
	Risk          string   `json:"risk"`
	Goal          string   `json:"goal"`
	OpenQuestions int      `json:"open_questions"`
	Tags          []string `json:"tags,omitempty"`
	// Extra are the brief intent's extra fields, by name.
	Extra map[string]any `json:"extra,omitempty"`
}

type Brief struct {
	Goal          string   `json:"goal"`
	Context       string   `json:"context"`
	Kind          string   `json:"kind"`
	Size          string   `json:"size"`
	Risk          string   `json:"risk"`
	RiskWhy       string   `json:"risk_why"`
	OpenQuestions []string `json:"open_questions"`
	Tags          []string `json:"tags,omitempty"`
	// Extra are the brief intent's extra fields, by name; ExtraVersions the
	// version of each the brief holds.
	Extra         map[string]any    `json:"extra,omitempty"`
	ExtraVersions map[string]string `json:"extra_versions,omitempty"`
}

type BriefView struct {
	State string    `json:"state"`
	Brief *Brief    `json:"brief,omitempty"`
	Model string    `json:"model,omitempty"`
	At    time.Time `json:"at,omitzero"`
	Error string    `json:"error,omitempty"`
	// Stale marks a brief that is due again: the pull request moved on.
	Stale bool `json:"stale"`
}

type BriefStatus struct {
	Ready       int       `json:"ready"`
	Pending     int       `json:"pending"`
	Failed      int       `json:"failed"`
	LastError   string    `json:"last_error,omitempty"`
	PausedUntil time.Time `json:"paused_until,omitzero"`
}

type RateLimit struct {
	Cost      int       `json:"cost"`
	Remaining int       `json:"remaining"`
	Limit     int       `json:"limit"`
	ResetAt   time.Time `json:"reset_at"`
}

type Health struct {
	Version string `json:"version"`
	// Build names the cockpit the daemon serves; a page that loaded another
	// reloads.
	Build     string      `json:"build"`
	Jobs      []JobStatus `json:"jobs"`
	Warnings  []string    `json:"warnings"`
	RateLimit RateLimit   `json:"rate_limit"`
	SlowSync  bool        `json:"slow_sync"`
	Viewer    string      `json:"viewer"`
	// Strings is a stamp of the client strings /api/strings serves, which changes with their locale and
	// words, so a client reads them again only then.
	Strings  string       `json:"strings,omitempty"`
	Paused   bool         `json:"paused"`
	PausedAt time.Time    `json:"paused_at,omitzero"`
	App      *AppStatus   `json:"app,omitempty"`
	Brief    *BriefStatus `json:"brief,omitempty"`
	// Briefs is the brief breaker; nil when briefs are off.
	Briefs *BriefsHealth `json:"briefs,omitempty"`
	// Notifier is whether the menu bar follows the daemon's events.
	Notifier bool `json:"notifier"`
	// StalledReviewHours is stalled.review, for a client that judges a pull
	// request the inventory does not hold.
	StalledReviewHours float64 `json:"stalled_review_hours"`
	// WorkspaceManagers name the workspace managers the daemon runs on, in
	// their configured order, such as "Claude Desktop" and "Orca".
	WorkspaceManagers []string `json:"workspace_managers,omitempty"`
	// GitAccess is, per remote host, how the daemon's own git network
	// operations went, sorted by host.
	GitAccess []GitAccess `json:"git_access,omitempty"`
	// Store is the store's schema version and state; nil from a daemon that
	// predates it.
	Store *StoreStatus `json:"store,omitempty"`
	// Plugins are the plugins the daemon runs, by id, and how each answers.
	Plugins []PluginHealth `json:"plugins,omitempty"`
}

// PluginHealth is a plugin the daemon runs: its status, one of loading,
// serving, degraded or down, and why in the plugin's words.
type PluginHealth struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	// FailingSince is since when the plugin fails to finish its report of
	// its units, whose last error Reason names.
	FailingSince time.Time `json:"failing_since,omitzero"`
}

// PluginReportFailing says a plugin cannot finish its report, a client string.
const PluginReportFailing = "cannot finish its report since {since}: {reason}"

// StoreStatus is the store as the daemon found it. A daemon whose store is
// not open answers only its health, with State saying why and Fix the
// command that gets past it.
type StoreStatus struct {
	// Version is the store's schema version and Reads the one this release
	// creates and migrates to.
	Version uint32 `json:"version"`
	Reads   uint32 `json:"reads"`
	// State is one of the Store* states.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Fix     string `json:"fix,omitempty"`
	// LastBackup is the newest copy of the store in the backups directory.
	LastBackup   string    `json:"last_backup,omitempty"`
	LastBackupAt time.Time `json:"last_backup_at,omitzero"`
}

// The states of StoreStatus: StoreOK is open; the others leave the store
// closed until a command fixes it or, for StoreBusy, the command finishes.
const (
	StoreOK             = "ok"
	StoreBusy           = "busy"
	StoreNeedsMigration = "needs-migration"
	StoreTooNew         = "too-new"
	StoreFailed         = "failed"
)

// GitAccess is the latest git network operation the daemon ran against a
// host and its latest success; LastOK is nil when none succeeded yet.
type GitAccess struct {
	Host   string            `json:"host"`
	Last   GitAccessOutcome  `json:"last"`
	LastOK *GitAccessOutcome `json:"last_ok,omitempty"`
}

// GitAccessOutcome is one git network operation: when, which (such as
// "fetch of acme/widget#7") and its error, "" when it succeeded.
type GitAccessOutcome struct {
	At    time.Time `json:"at"`
	Op    string    `json:"op"`
	Error string    `json:"error,omitempty"`
}

// GitAccessRecord is an outcome another process saw against Host, such as
// doctor --git's ls-remote, for the daemon to keep with its own.
type GitAccessRecord struct {
	Host string `json:"host"`
	GitAccessOutcome
}

type JobStatus struct {
	Name    string        `json:"name"`
	Every   time.Duration `json:"every"`
	Timeout time.Duration `json:"timeout"`
	LastRun time.Time     `json:"last_run"`
	LastOK  time.Time     `json:"last_ok"`
	LastErr string        `json:"last_error"`
	Running bool          `json:"running"`
	// Stuck says the running run outlived its timeout by the watchdog's
	// grace, measured on the run's own deadline.
	Stuck bool `json:"stuck,omitempty"`
	// Dump is the goroutine dump the daemon wrote while the current or last
	// run was stuck past its timeout; "" for none.
	Dump string `json:"dump,omitempty"`
}

// MeterStat is the metered cost of one resource, or of one operation of it
// when Op is set.
type MeterStat struct {
	Res         string `json:"res"`
	Op          string `json:"op,omitempty"`
	Calls       int64  `json:"calls"`
	Spawns      int64  `json:"spawns,omitempty"`
	Errors      int64  `json:"errors,omitempty"`
	NotModified int64  `json:"not_modified,omitempty"`
	Points      int64  `json:"points,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
	Rows        int64  `json:"rows,omitempty"`
	DurMS       int64  `json:"dur_ms,omitempty"`
	MaxMS       int64  `json:"max_ms,omitempty"`
}

// Load is the daemon's cost since Since, per resource (Op is empty).
type Load struct {
	Since time.Time   `json:"since"`
	Stats []MeterStat `json:"stats"`
	// CLIOps are the workspace manager's operations that spawned its CLI,
	// per op.
	CLIOps []MeterStat `json:"cli_ops,omitempty"`
	// Fallbacks is how many calls went to the CLI because the manager's
	// runtime drifted; nil when the manager does not count them.
	Fallbacks *int64 `json:"fallbacks,omitempty"`
}

// AppStatus is what the menu bar app reports about itself.
type AppStatus struct {
	State         string `json:"state"`
	Notifications string `json:"notifications"`
}

type ActionRequest struct {
	Until      string `json:"until"`
	UntilState bool   `json:"until_state"`
	Guidance   string `json:"guidance"`
	AgentHome  string `json:"agent_home,omitempty"`
	Force      bool   `json:"force,omitempty"`
	// Basis is the action state's basis the client saw; the daemon refuses
	// the action when the row no longer rests on it.
	Basis string `json:"basis,omitempty"`
	// Inputs are the intent's declared inputs, by name.
	Inputs map[string]any `json:"inputs,omitempty"`
	// OptionID, Yes, No and Source answer a question; Guidance is the
	// answer's text, a note to an option, yes or no. Source is cockpit,
	// notification, tui or terminal.
	OptionID string `json:"option_id,omitempty"`
	Yes      bool   `json:"yes,omitempty"`
	No       bool   `json:"no,omitempty"`
	Source   string `json:"source,omitempty"`
	// NoBrief starts a review, address or run without waiting for the
	// brief.
	NoBrief bool `json:"no_brief,omitempty"`
	// Items and Task tie what the action's turn drafts to the item ids of the unit and the task it
	// was asked from.
	Items []string `json:"items,omitempty"`
	Task  string   `json:"task,omitempty"`
	// Manager is the workspace manager that creates the turn's worktree, ""
	// for the configured ones; Parent is the caller's worktree, the new
	// one's parent where its manager keeps parents.
	Manager string `json:"manager,omitempty"`
	Parent  string `json:"parent,omitempty"`
}

// ActionResult carries, for an action an intake runs, the intake that
// accepted it instead of the action's output.
// AnswerQueued is the output line of an answer that waits for its busy
// agent to stop.
const AnswerQueued = "answer queued; the agent session is told of it when the agent stops"

type ActionResult struct {
	OK     bool     `json:"ok"`
	Output []string `json:"output,omitempty"`
	Intake *Intake  `json:"intake,omitempty"`
	// Seq is the turn an intent started headless, answered 202; 0 otherwise.
	Seq int64 `json:"seq,omitempty"`
	// Copy is what the action produced for the person to paste elsewhere; a client puts it on the
	// clipboard, or shows it where it cannot. Output then says what was copied.
	Copy *Copy `json:"copy,omitempty"`
}

// Copy is a text to put on the clipboard: Text as plain text, HTML the same text formatted, "" for none.
type Copy struct {
	Text string `json:"text"`
	HTML string `json:"html,omitempty"`
}

// PauseRequest pauses or resumes the repositories in Repos and the pull
// requests in PRs; naming neither pauses or resumes everything.
type PauseRequest struct {
	Paused bool     `json:"paused"`
	Repos  []string `json:"repos,omitempty"` // owner/repo
	PRs    []string `json:"prs,omitempty"`   // owner/repo#n
}

type ExploreRequest struct {
	Query string `json:"query"`
}

// Candidate is a pull request Explore found, with what deciding whether to
// help on it needs.
type Candidate struct {
	Unit           unit.Unit `json:"unit"`
	Label          string    `json:"label"`
	URL            string    `json:"url"`
	Title          string    `json:"title"`
	Author         string    `json:"author"`
	State          string    `json:"state"`
	IsDraft        bool      `json:"draft"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Additions      int       `json:"additions"`
	Deletions      int       `json:"deletions"`
	ChangedFiles   int       `json:"changed_files"`
	HeadBranch     string    `json:"head"`
	BaseBranch     string    `json:"base"`
	ReviewDecision string    `json:"review_decision"`
	ReviewRequests []string  `json:"review_requests"` // logins and team:org/slug
	ChecksState    string    `json:"checks"`
	Comments       int       `json:"comments"`
	// MyReview is the viewer's latest review state, "" when none.
	MyReview       string     `json:"my_review"`
	MyReviewOnHead bool       `json:"my_review_on_head"`
	Brief          *BriefView `json:"brief,omitempty"`
	// Actions are what the pull request offers now, as its row would.
	Actions []ActionState `json:"actions"`
}

type ExploreResult struct {
	Query      string      `json:"query"` // what GitHub was asked
	Read       string      `json:"read"`  // how the input was read
	Empty      string      `json:"empty,omitempty"`
	Total      int         `json:"total"`
	Candidates []Candidate `json:"candidates"`
	Cost       int         `json:"cost"`
	RateLimit  RateLimit   `json:"rate_limit"`
	Recent     []string    `json:"recent"`
}

// RemoveCleanRequest names the view whose tasks' clean workspaces to remove.
type RemoveCleanRequest struct {
	View string `json:"view"`
}

type RemoveCleanResult struct {
	Removed []Named `json:"removed"`
	Kept    []Kept  `json:"kept"`
}

// Named is a unit with its label.
type Named struct {
	Unit  unit.Unit `json:"unit"`
	Label string    `json:"label"`
}

type Kept struct {
	Named
	Reason    string `json:"reason"`
	Detail    string `json:"detail,omitempty"`
	Source    string `json:"source,omitempty"`
	Forceable bool   `json:"forceable,omitempty"`
}

type ActivityItem struct {
	Event Event `json:"event"`
	// Label is the event's unit as people read it; "" for none.
	Label  string `json:"label,omitempty"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Author string `json:"author"`
	State  string `json:"state"`
	Mine   bool   `json:"mine"`
}

type CheckDetail struct {
	Name    string   `json:"name"`
	URL     string   `json:"url,omitempty"`
	Summary string   `json:"summary,omitempty"`
	Steps   []string `json:"steps,omitempty"`
}

// Info is the cockpit address the daemon writes for the command line.
type Info struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

// Resolved is the unit an address lands in; Found is false when no plugin
// reads the address.
type Resolved struct {
	Unit  unit.Unit `json:"unit"`
	Found bool      `json:"found"`
}
