// Package cli implements the subcommands.
package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wloophq/wloop/internal/brief"
	psource "github.com/wloophq/wloop/internal/plugins/source"
	"github.com/wloophq/wloop/internal/readmodel"
	"github.com/wloophq/wloop/internal/readmodel/prrow"
	"github.com/wloophq/wloop/pkg/plugin"
	"github.com/wloophq/wloop/pkg/procgroup"

	"github.com/wloophq/wloop/internal/adapter/store/inventory"
	"github.com/wloophq/wloop/internal/api"
	"github.com/wloophq/wloop/internal/brand"
	"github.com/wloophq/wloop/internal/client/harness"
	"github.com/wloophq/wloop/internal/client/menubar"
	"github.com/wloophq/wloop/internal/client/menubar/macos"
	"github.com/wloophq/wloop/internal/client/texts"
	"github.com/wloophq/wloop/internal/client/window"
	"github.com/wloophq/wloop/internal/config"
	"github.com/wloophq/wloop/internal/core/automation"
	"github.com/wloophq/wloop/internal/core/change"
	"github.com/wloophq/wloop/internal/core/gates"
	"github.com/wloophq/wloop/internal/core/intake"
	coreitems "github.com/wloophq/wloop/internal/core/items"
	"github.com/wloophq/wloop/internal/core/memory"
	"github.com/wloophq/wloop/internal/core/messages"
	"github.com/wloophq/wloop/internal/core/outbox"
	"github.com/wloophq/wloop/internal/core/port"
	"github.com/wloophq/wloop/internal/core/setup"
	coresweep "github.com/wloophq/wloop/internal/core/sweep"
	coretasks "github.com/wloophq/wloop/internal/core/tasks"
	"github.com/wloophq/wloop/internal/core/turns"
	coreusage "github.com/wloophq/wloop/internal/core/usage"
	"github.com/wloophq/wloop/internal/core/views"
	"github.com/wloophq/wloop/internal/core/wakes"
	"github.com/wloophq/wloop/internal/core/workspaces"
	"github.com/wloophq/wloop/internal/daemon"
	dintent "github.com/wloophq/wloop/internal/domain/intent"
	dinv "github.com/wloophq/wloop/internal/domain/inventory"
	"github.com/wloophq/wloop/internal/domain/pr"
	"github.com/wloophq/wloop/internal/domain/round"
	"github.com/wloophq/wloop/internal/domain/task"
	dturn "github.com/wloophq/wloop/internal/domain/turn"
	"github.com/wloophq/wloop/internal/domain/unit"
	"github.com/wloophq/wloop/internal/domain/workflow"
	wsdomain "github.com/wloophq/wloop/internal/domain/workspace"
	"github.com/wloophq/wloop/internal/gitx"
	"github.com/wloophq/wloop/internal/meter"
	"github.com/wloophq/wloop/internal/plugins/host"
	"github.com/wloophq/wloop/internal/turn"
	"github.com/wloophq/wloop/internal/workspace"
)

var Version = "dev"

// Recorder receives the loop's own events; nil records nothing.
type Recorder interface {
	Record(ctx context.Context, ev dinv.Event) error
	// RecordUnit is Record for an event on any unit.
	RecordUnit(ctx context.Context, ev port.Event) error
	Overrides(ctx context.Context) (map[pr.Ref]dinv.Override, error)
	// FirstRoundBlocks maps each unit whose round is blocked to its
	// round_blocked event.
	FirstRoundBlocks(ctx context.Context) (map[unit.Unit]port.Event, error)
	KeepNextGuidance(ctx context.Context, ref pr.Ref, guidance string) error
	TakeNextGuidance(ctx context.Context, ref pr.Ref) (string, error)
	// OpenQuestions maps each pull request to the intents whose newest turn
	// is asked.
	OpenQuestions(books map[unit.Unit]dturn.Book) map[pr.Ref]map[string]bool
}

// Rounds is the round state's repository and the pause, in the daemon's
// store.
type Rounds interface {
	coresweep.Rounds
	Save(ctx context.Context, st *round.Store) error
	AgentHome(ctx context.Context, ref pr.Ref) (string, error)
	SetPause(ctx context.Context, p round.Pause) error
}

// Briefing tells the sweep whether a round's brief is ready and which
// intakes are open.
type Briefing interface {
	BriefReady(ctx context.Context, u unit.Unit) (intake.Readiness, error)
	OpenIntakes(ctx context.Context) ([]intake.Intake, error)
}

// Env groups dependencies so commands can be tested without touching the real
// environment.
type Env struct {
	Out io.Writer
	Err io.Writer
	// In is the standard input profile add reads its text from.
	In io.Reader

	// budget is the GitHub plugin's budget as it last named it.
	budget *githubBudget
	Git    gitx.Git
	// Files is what removals read of the file system; nil reads it directly.
	Files workspaces.Files
	// WS is every enabled workspace manager, in the configured order.
	WS *workspace.Set
	// Sh runs the auxiliary commands of doctor, app install and clone.
	Sh func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Open runs the opener of a URL, which may leave the app it starts
	// running; nil runs it through Sh.
	Open func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Stdout runs a command for its standard output alone.
	Stdout func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Clipboard puts text on the clipboard; nil uses the system's.
	Clipboard func(text string) error

	LoadConfig func() (config.Config, error)
	// Languages are the system's preferred languages a serve shows its texts in when ui.locale is empty;
	// nil detects none, so texts read in English.
	Languages func() []string
	// IntentRecheck is how long the intent registry trusts the profile's stamp; zero rechecks on every read.
	IntentRecheck time.Duration
	// ViewDebounce is how long serve's view sinks gather wakes before they flush; zero is views.FlushDebounce.
	ViewDebounce time.Duration
	ConfigPath   string
	StateDir     string
	Home         string
	// HomeOverride is the session home a round by hand brings; nil reads
	// the caller's from Getenv.
	HomeOverride *string
	Now          func() time.Time
	Rec          Recorder
	// Rounds is the daemon's; a command line process has none.
	Rounds Rounds
	// Store, Turns and Views are the daemon's; a command line process has
	// none, and its rounds keep no turn.
	Store *inventory.Store
	// planReads are the pull requests a sweep plans from; nil reads Store.
	planReads dinv.PlanInputs
	Turns     *turns.Service
	Views     *views.Service
	// Briefing is the daemon's; nil sends every automatic round without
	// asking for its brief.
	Briefing Briefing
	// facts are the stored facts a command line process read from the
	// daemon, for the turns it renders; nil reads none.
	facts turn.FactsReader
	// intents is the registry cache and the viewer's login, created on first use.
	intents *envIntents
	// cfg is the configuration a serve holds; nil outside serve.
	cfg *config.Holder
	// Socket is the daemon's; empty means no daemon is reachable.
	Socket string
	// Getenv reads the environment of the agent session that runs hook, turn
	// and instructions.
	Getenv func(string) string
	// Harness reads the hook payloads and the session identity of that session.
	Harness harness.Set
	// Executable is the binary the LaunchAgent runs.
	Executable string
	// ReinstallPlugins installs the plugins' vocabulary again once install
	// placed the release's, which the process read before it; nil skips it.
	ReinstallPlugins func() error

	// The native menu bar and the process exit; tests replace them.
	NativeAvailable func() bool
	// RunNative runs the app's native loop; setup's host is nil when the app
	// shows no window of its own.
	RunNative  func(win config.Window, words *texts.Catalog, setup func(menubar.Tray, menubar.Notifier, window.Host))
	QuitNative func()
	Exit       func(code int)
	// Reexec replaces this process with Executable, same arguments.
	Reexec func() error
	// Agents are the supported agents by name.
	Agents map[string]turns.Agent
	// Usage reads the tokens of each agent's turns by name; a kind
	// without one has no usage.
	Usage map[string]coreusage.Reader
	// Homes are the configuration homes of each agent by name.
	Homes map[string]setup.HomeKind
	// Managers are the supported workspace managers by name; nil keeps WS
	// whatever the config selects.
	Managers map[string]ManagerEntry

	// plugins are the plugins found on disk, which serve runs; nil when
	// none is.
	plugins []host.Plugin
	// pluginKind is serve's source kind: the clients and the snapshots of
	// the source plugins it runs.
	pluginKind *psource.Kind
	// pluginRuns are the ids of the plugins serve runs.
	pluginRuns []string
	// pluginLauncher starts serve's plugins; nil starts their binaries.
	pluginLauncher plugin.Launcher
	// reports are what the source plugins last reported, as a test derives
	// them over a store; nil reads the running plugins' reports.
	reports func(store *inventory.Store) readmodel.Reports
	// briefsHeard holds the brief queue that hears of each brief a plugin
	// writes through its broker; nil outside serve.
	briefsHeard *atomic.Pointer[brief.Queue]
	// jobRunner holds the server whose jobs a plugin wakes through its broker; nil outside serve.
	jobRunner *atomic.Pointer[daemon.Server]
	// starts is the turn starter serve builds once for every server it
	// runs; nil outside serve.
	starts *servedStarts
	// pluginEffects applies a provider's plugin effects in place of its
	// running plugin; nil asks the plugin.
	pluginEffects func(p unit.ProviderID) (effectApplier, bool)
	// forge is the forge's plugin the round commands call; nil calls the
	// running plugin, else the one in process.
	forge forgeCalls

	// noJobs is serve --no-jobs: the daemon plans no round and writes no
	// Orca card; it still writes unit cards and derived items to its store.
	noJobs bool
	// changes is serve's one change log; nil outside serve.
	changes *change.Log
	// storeStatus is the store as serve opened it, for the health.
	storeStatus *api.StoreStatus
	// meter is the registry serve attaches to its context.
	meter *meter.Registry
	// gitAccess keeps how serve's git network operations went per host.
	gitAccess *daemon.GitAccessLog
	// gitFlush waits for the records handed to the recorder so far.
	gitFlush func()
	// ports puts the workspace manager behind the turns' sessions and the
	// views' sinks; nil is the manager entry's.
	ports func(store *inventory.Store, cfg config.Config) (turns.Sessions, []views.Sink)
	// served is the daemon's turns and views, built once per daemon.
	served *servedTurns
	// resolve is the daemon's own resolver of an address to its unit, set
	// when this Env runs the daemon, so it does not ask itself over the API.
	resolve func(ctx context.Context, address string) (unit.Unit, bool, error)
	// background is the work serve starts on its contexts, which it waits for
	// before it closes the store.
	background *sync.WaitGroup
	// items is the daemon's one items ledger; every writer of items shares it.
	items *coreitems.Ledger
	// tasks and messages are the daemon's tasks and Inbox messages, built once per daemon; tasksMe is the
	// user's identity the tasks reconcile with.
	tasks   *coretasks.Service
	tasksMe *identity
	// wakes match the tasks' wakes, built with tasks; wakeFacts are a task's facts their conditions read, once
	// serve wired the task subject.
	wakes     *wakes.Service
	wakeFacts func(ctx context.Context, t task.Task) (workflow.Facts, error)
	// taskHeld says whether the loop still holds a task, once serve wired the task subject.
	taskHeld func(ctx context.Context, t task.Task) (bool, error)
	// takenApart says whether the user took a pair of tasks apart, once serve wired the task subject.
	takenApart coretasks.TakenApart
	// pluginsOff holds the plugins the daemon serves disabled, by config or build; empty until serveTasks.
	pluginsOff *atomic.Pointer[[]unit.ProviderID]
	messages   *messages.Service
	// outbox is the daemon's drafts, built once per daemon by serveOutbox.
	outbox *outbox.Service
	// outboxBuilt closes once serve set outbox, which the messages' background passes read; nil when serve does not
	// build one.
	outboxBuilt chan struct{}
	// testPublishers stand, by provider, for the publishers of the modules serve builds; set only by ServeForTest.
	testPublishers map[unit.ProviderID]port.Effects
	// gates are the daemon's decisions waiting on the user, built once per daemon by newGates; gateReader
	// reads them.
	gates      *gates.Service
	gateReader gates.Reader
	// gatesMu guards gates, gateReader and messages, which serve builds on first use from more than one
	// goroutine; gatesLock reads it, the package's one lock for an Env not built through owning.
	gatesMu *sync.Mutex
	// consequences apply the resolved plan and trust gates: the daemon
	// serve built, nil before it.
	consequences gateConsequences
	// linkStates holds the daemon serve built, whose read model gives the task facts their links' states and
	// which runs turn.start's prepares; nil outside serve, and empty until serve built the daemon.
	linkStates *atomic.Pointer[daemon.Server]
	// headlessSwept is set once the headless turns a stop cut short were ended, so a later serve of
	// this process never ends a run it started.
	headlessSwept bool
	// omniboxSwept is set once the omnibox snapshots a stopped process left were removed, so a later serve
	// never removes a snapshot a running call of this process reads.
	omniboxSwept bool
	// memory reads what the turns of a task learned, built once per daemon by serveMemory.
	memory *memory.Service
	// callBudget books the headless calls that are not turns, the omnibox's, against
	// the headless caps; rebuilt by each serve pass.
	callBudget *turns.Budget
	// configMu serializes a serve's edits of the config file; nil outside a serve, whose one command edits once.
	configMu *sync.Mutex
	// started is the daemon's start-up reconcile, run once per daemon.
	started *startedOnce
	// interrupted is set once the brief runs a stopped daemon left running
	// are marked interrupted.
	interrupted *atomic.Bool
	// engine runs the workflows; nil until newEngine builds it.
	engine *automation.Engine
	// authorFacts are the views' facts provider; nil until a serve sets it.
	authorFacts *lateFacts
	// placementSources are the plugins' placement hints and defaults; nil outside serve.
	placementSources *placementSources
	// slack is how the Slack commands and the daemon reach the Keychain, Slack and the browser.
	slack slackEnv
	// hosted are the services serve builds after the plugins start, which
	// their brokers read; nil until serve starts the plugins.
	hosted *hostedLate
	// payloads are the enabled plugins' turn payload readers; nil outside serve.
	payloads map[unit.ProviderID]turn.PayloadReader
	// payloadPlanner builds GitHub's turn payloads in place of the running
	// plugin; nil is the running plugin.
	payloadPlanner func() (psource.PayloadPlanner, error)
	// effectProblems are the turn effects that went unapplied, which the
	// daemon's health lists.
	effectProblems *effectProblems
	// briefReader reads GitHub's brief inputs in place of the running
	// plugin; nil is the running plugin.
	briefReader func() (briefReader, error)
	// identityReader reads the viewer GitHub names in place of the running
	// plugin; nil is the running plugin.
	identityReader func() (identityReader, error)
}

// owning is e with the state an Env owns, which its copies share: the
// work it starts in the background and waits for, its unapplied turn
// effects and the GitHub plugin's budget. Every Env that serves is built
// through it.
func (e *Env) owning() *Env {
	e.background = &sync.WaitGroup{}
	e.gatesMu = &sync.Mutex{}
	e.effectProblems = &effectProblems{}
	e.budget = &githubBudget{}
	return e
}

func NewEnv() *Env {
	exe, err := os.Executable()
	if err != nil {
		exe = brand.StateDir()
	}
	stateDir := config.StateDir()
	managers := defaultManagers()
	agents, homes, protocols := agentRegistries(defaultAgents())
	home := config.Home()
	e := (&Env{
		plugins:          installed,
		ReinstallPlugins: InstallPlugins,
		Out:              os.Stdout,
		Err:              os.Stderr,
		In:               os.Stdin,
		Git:              gitx.New(),
		WS:               newSet(managers, Defaults().WorkspaceManagers),
		Sh:               execSh,
		Open:             execOpen,
		Stdout:           execStdout,
		LoadConfig:       func() (config.Config, error) { return config.Load(Defaults()) },
		IntentRecheck:    intentRecheck,
		ConfigPath:       config.Path(),
		StateDir:         stateDir,
		Home:             home,
		Now:              time.Now,
		Socket:           config.DaemonSocket(),
		Getenv:           os.Getenv,
		Executable:       exe,
		Harness:          harnessOf(protocols, managers),

		Languages:       preferredLanguages,
		NativeAvailable: macos.Available,
		RunNative:       macNative(filepath.Join(stateDir, "notify")).run,
		QuitNative:      macos.Quit,
		Exit:            os.Exit,
		Reexec:          func() error { return syscall.Exec(exe, os.Args, os.Environ()) }, //nolint:gosec // G702: re-executes this binary with its own arguments
		Agents:          agents,
		Homes:           homes,
		Usage:           defaultUsage(home),
		Managers:        managers,
	}).owning()
	e.intents = newEnvIntents(e)
	return e
}

// agentEntry is what the loop runs on one coding agent.
type agentEntry struct {
	Kind     turns.Agent
	Home     setup.HomeKind
	Protocol harness.Protocol
}

func agentRegistries(entries map[string]agentEntry) (map[string]turns.Agent, map[string]setup.HomeKind, map[string]harness.Protocol) {
	kinds, homes, protocols := map[string]turns.Agent{}, map[string]setup.HomeKind{}, map[string]harness.Protocol{}
	for name, a := range entries {
		kinds[name], homes[name], protocols[name] = a.Kind, a.Home, a.Protocol
	}
	return kinds, homes, protocols
}

// harnessOf falls back to the default config's agent and workspace manager
// when a session's environment names neither.
func harnessOf(agents map[string]harness.Protocol, managers map[string]ManagerEntry) harness.Set {
	sessions := map[string]harness.SessionEnv{}
	for name, m := range managers {
		if m.Session != nil {
			sessions[name] = m.Session
		}
	}
	return harness.Set{SessionEnvs: sessions, Agents: agents, DefaultAgent: Defaults().Agent, Cwd: func() string {
		wd, _ := os.Getwd()
		return wd
	}}
}

// managerSessions is a manager's processes with the manager's name, as the
// turns' router takes them.
type managerSessions interface {
	turns.ManagerSessions
	Name() string
}

// ManagerEntry is what the loop runs on one workspace manager.
type ManagerEntry struct {
	// Display names the manager in messages, such as "Orca".
	Display string
	// Binary is the manager's executable, as doctor looks it up on PATH; "" for none.
	Binary string
	// Control are the command prefixes and ControlPaths the paths that drive
	// the manager: no session the loop starts may run or read them.
	Control      [][]string
	ControlPaths []string
	// SessionVar is the variable the manager sets, in its sessions' agent
	// process, to the handle of the process.
	SessionVar string
	// Session reads the identity the manager gives a session from its environment.
	Session harness.SessionEnv
	// Sink is the view sink whose columns the manager's workspace statuses
	// are, "" for none; Columns are its default columns by semantic status.
	Sink    string
	Columns map[string]string
	New     func() workspace.Manager
	// Ports are the processes and sinks on ws; reloads ws starts on its own run under
	// ctx, and its changes are noted in changes, which may be nil.
	Ports func(ctx context.Context, ws workspace.Manager, prs prrow.ReportedPRs, cfg config.Config, changes *change.Log) (managerSessions, []views.Sink, error)
	// Homes lists agent homes the manager keeps for kind under userHome.
	Homes func(userHome, kind string) []string
	// Available is nil when the manager is installed and this release can
	// drive it, else why not; nil Available is always available.
	Available func(ctx context.Context) error
	// Advice is what doctor tells about an available manager that it cannot check.
	Advice []Advice
}

// Advice is one doctor line about a manager: what it is, why, and the fix.
type Advice struct{ Name, Info, Fix string }

func (e *Env) managers() map[string]ManagerEntry {
	if e.Managers != nil {
		return e.Managers
	}
	return defaultManagers()
}

// newSet is the managers names enables, in their order; a name with no entry is skipped.
func newSet(all map[string]ManagerEntry, names []string) *workspace.Set {
	var ms []workspace.Manager
	for _, n := range names {
		if k, ok := all[n]; ok && k.New != nil {
			ms = append(ms, k.New())
		}
	}
	return workspace.NewSet(ms...)
}

// enabledEntries are the registry entries of cfg's managers, in order.
func (e *Env) enabledEntries(cfg config.Config) []namedEntry {
	all := e.managers()
	var out []namedEntry
	for _, n := range cfg.WorkspaceManagers {
		if k, ok := all[n]; ok {
			out = append(out, namedEntry{n, k})
		}
	}
	return out
}

type namedEntry struct {
	name string
	ManagerEntry
}

// boardEntry is the first of cfg's managers with a board, whose sink the
// workspace statuses are written to; ok is false when none has one.
func (e *Env) boardEntry(cfg config.Config) (ManagerEntry, bool) {
	for _, k := range e.enabledEntries(cfg) {
		if k.Sink != "" {
			return k.ManagerEntry, true
		}
	}
	return ManagerEntry{}, false
}

// boardSink is boardEntry's sink, "" without one.
func (e *Env) boardSink(cfg config.Config) string {
	k, _ := e.boardEntry(cfg)
	return k.Sink
}

// controlBinary is the binary of the first of cfg's managers that has one,
// which the probe's instructions name; "" for none.
func (e *Env) controlBinary(cfg config.Config) string {
	for _, k := range e.enabledEntries(cfg) {
		if k.Binary != "" {
			return k.Binary
		}
	}
	return ""
}

// controlSurface is what drives every manager of cfg, and what holds the user's approval rules, which a session
// the loop starts may neither run nor read. The managers' own binaries stay out of it, so a session can open
// the manager's browser or hand work to another worktree.
func (e *Env) controlSurface(cfg config.Config) turns.Control {
	var c turns.Control
	for _, k := range e.enabledEntries(cfg) {
		c.Commands = append(c.Commands, k.Control...)
		c.Paths = append(c.Paths, k.ControlPaths...)
	}
	r := e.rulesSurface(cfg)
	c.Commands, c.Paths = append(c.Commands, r.Commands...), append(c.Paths, r.Paths...)
	return c
}

// rulesSurface is what holds the user's approval rules and decisions: the profile, the configuration, the
// store and its backups, and the loop's commands that write them. A session that wrote a rule there would
// release its own drafts.
func (e *Env) rulesSurface(cfg config.Config) turns.Control {
	var c turns.Control
	for _, cmd := range slices.Compact([]string{brand.Command, e.loopCommand(), strings.Trim(e.loopCommand(), "'")}) {
		c.Commands = append(c.Commands, []string{cmd, "config", "set"}, []string{cmd, "config", "unset"}, []string{cmd, "store"},
			[]string{cmd, "profile", "add"})
	}
	if e.ConfigPath != "" {
		c.Paths = append(c.Paths, e.ConfigPath, filepath.Dir(e.ConfigPath))
	}
	if cfg.Profile != "" {
		c.Paths = append(c.Paths, cfg.Profile)
	}
	if e.StateDir != "" {
		store := e.storePath()
		c.Paths = append(c.Paths, store, store+"-wal", store+"-shm", filepath.Join(e.StateDir, "backups"))
	}
	return c
}

// loadConfig is the serve's held config while a serve runs, else the file's.
func (e *Env) loadConfig() (config.Config, error) {
	if e.cfg != nil {
		return e.cfg.Config(), e.cfg.Err()
	}
	return e.readConfig()
}

// readConfig is LoadConfig's config with each sink's default columns.
func (e *Env) readConfig() (config.Config, error) {
	cfg, err := e.LoadConfig()
	return cfg.WithColumns(e.sinkColumns()), err
}

func (e *Env) defaultConfig() config.Config { return Defaults().WithColumns(e.sinkColumns()) }

func (e *Env) sinkColumns() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, m := range e.managers() {
		if m.Sink != "" {
			out[m.Sink] = m.Columns
		}
	}
	return out
}

// column is the column for status of the sink cfg's board writes its
// statuses to, "" without one.
func (e *Env) column(cfg config.Config, status string) string {
	return cfg.Column(e.boardSink(cfg), status)
}

// setColumn moves workspace ws to the column for status, and does nothing
// when its manager has no board or the board no such column.
func (e *Env) setColumn(ctx context.Context, cfg config.Config, ws wsdomain.Workspace, status string) error {
	column := e.column(cfg, status)
	if column == "" {
		return nil
	}
	m, err := e.WS.For(ctx, ws)
	if err != nil {
		return err
	}
	b, ok := workspace.Capability[workspace.Board](m)
	if !ok {
		return nil
	}
	return b.SetStatus(ctx, ws.ID, column)
}

// useConfiguredManager runs WS on the config's workspace managers. A config
// that does not load keeps the defaults, for the command to report.
func (e *Env) useConfiguredManager() error {
	cfg, err := e.LoadConfig()
	if err != nil {
		return nil
	}
	for _, n := range cfg.WorkspaceManagers {
		if _, ok := e.Managers[n]; !ok {
			return unknownManager(n, e.Managers)
		}
	}
	if !slices.Equal(e.WS.Names(), cfg.WorkspaceManagers) {
		e.WS = newSet(e.Managers, cfg.WorkspaceManagers)
	}
	return nil
}

func unknownManager(name string, all map[string]ManagerEntry) error {
	return fmt.Errorf("workspace_managers names %q, which is not supported; supported: %s", name, strings.Join(managerNames(all), ", "))
}

func managerNames(all map[string]ManagerEntry) []string { return slices.Sorted(maps.Keys(all)) }

func execStdout(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := procgroup.Run(cmd)
	return out.Bytes(), err
}

func execSh(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := procgroup.Run(cmd)
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s: %s", name, strings.TrimSpace(firstNonEmpty(out.String(), err.Error())))
	}
	return out.Bytes(), nil
}

// execOpen runs an opener, which may start the app as its own child: what
// the opener leaves is not stopped, and its output is let go once it exits.
func execOpen(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := procgroup.RunInGroup(cmd); err != nil {
		return out.Bytes(), fmt.Errorf("%s: %s", name, strings.TrimSpace(firstNonEmpty(out.String(), err.Error())))
	}
	return out.Bytes(), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// devUsage is the help of the developer tools, which 'help dev' prints.
var devUsage = `DEVELOPER TOOLS
  eval-instructions [--scenario <glob>]...
                                  Judge the rendered instructions of the eval scenarios and write
                                  the report under the state directory's eval/
  eval-correlation --cases <dir> --out <dir> [--max-usd 2] [--prompt <file>]
                                  Run the task correlation judgment over synthetic cases with the
                                  configured agent; write its precision and recall under --out
  slack eval export|run|score|optimize ...
                                  The extraction eval: export fixtures from the store, run and score
                                  them against the bar, propose a prompt from the dev judgments
  profile try <url> --why <file.json>
                                  Render that workflow's why (a JSON workflow.Why; durations and times
                                  as strings) in the review round's instructions and print it
  serve [--no-jobs] [--mcp-port <n>]
                                  --no-jobs serves the APIs and MCP only; --mcp-port serves MCP on
                                  that port instead of mcp.port, for manual checks
`

// command is how text a person reads names the CLI.
func (e *Env) command() string { return brand.Command }

// configuredManagerDisplay names the config's workspace managers, else, when
// the config does not load, the ones WS runs.
func (e *Env) configuredManagerDisplay() string {
	cfg, err := e.loadConfig()
	if err != nil {
		return e.managerDisplay()
	}
	return e.displayOf(cfg.WorkspaceManagers)
}

func Run(ctx context.Context, e *Env, args []string) int {
	if (len(args) == 0 || len(args) == 1 && strings.HasPrefix(args[0], "-psn_")) && macos.InBundle(e.Executable) {
		args = []string{"app"}
	}
	if len(args) == 0 {
		args = []string{"help"}
	}
	if !slices.Contains([]string{"help", "--help", "-h"}, args[0]) {
		if handled, err := e.commandHelp(args); handled {
			if err != nil {
				fmt.Fprintf(e.Err, "%s error: %v\n", e.stamp(), err)
				return 1
			}
			return 0
		}
	}

	var err error
	if e.Managers != nil && !slices.Contains([]string{"hook", "help", "--help", "-h", "version", "--version", "-v"}, args[0]) {
		if err := e.useConfiguredManager(); err != nil && args[0] != "doctor" && args[0] != "config" {
			fmt.Fprintf(e.Err, "%s error: %v\n", e.stamp(), err)
			return 1
		}
	}
	if run, ok := commands()[args[0]]; ok {
		err = run(ctx, e, args[1:])
	} else if d, ok := e.loadedIntents().Registry.Get(dintent.Name(args[0])); ok && d.UserFacing {
		err = runIntent(ctx, e, d, args[1:])
	} else if _, broken := e.loadedIntents().Broken[dintent.Name(args[0])]; broken {
		err = e.brokenIntent(args[0])
	} else if id, ok := e.pluginCommand(args[0]); ok {
		err = runPluginCLI(ctx, e, id, args[1:])
	} else {
		err = e.unknownCommand(args[0])
	}

	var code exitCode
	if errors.As(err, &code) {
		return int(code)
	}
	if errors.Is(err, errRebuilt) {
		return exitRebuilt
	}
	if errors.Is(err, errDetached) {
		return exitDetached
	}
	var usage usageError
	if errors.As(err, &usage) {
		fmt.Fprintln(e.Err, usage.Error())
		return 2
	}
	if err != nil {
		fmt.Fprintf(e.Err, "%s error: %v\n", e.stamp(), err)
		var detailed interface {
			Detail() string
			DetailSource() string
		}
		if errors.As(err, &detailed) && detailed.Detail() != "" {
			if src := detailed.DetailSource(); src != "" {
				fmt.Fprintf(e.Err, "%s: %s\n", src, detailed.Detail())
			} else {
				for _, l := range strings.Split(detailed.Detail(), "\n") {
					fmt.Fprintf(e.Err, "  %s\n", l)
				}
			}
		}
		var hinted interface{ Hint() string }
		if errors.As(err, &hinted) && hinted.Hint() != "" {
			fmt.Fprintln(e.Err, hinted.Hint())
		}
		return 1
	}
	return 0
}

// command runs one of the commands the loop has whatever the registry holds.
type command func(ctx context.Context, e *Env, args []string) error

// exitCode is a command's exit code when it printed its own outcome.
type exitCode int

func (c exitCode) Error() string { return fmt.Sprintf("exit %d", int(c)) }

// commands are the loop's own commands by name; every user-facing intent of
// the registry adds its own.
func commands() map[string]command {
	prAction := func(name string) command {
		return func(ctx context.Context, e *Env, args []string) error { return runPRAction(ctx, e, name, args) }
	}
	version := func(_ context.Context, e *Env, _ []string) error {
		_, err := fmt.Fprintln(e.Out, Version)
		return err
	}
	help := func(_ context.Context, e *Env, args []string) error { return runHelp(e, args) }
	out := map[string]command{
		"status":            runStatus,
		"tui":               runTUI,
		"take-over":         runTakeOver,
		"intake":            runIntake,
		"timings":           runTimings,
		"plan":              runPlan,
		"workflows":         runWorkflows,
		"doctor":            runDoctorCommand,
		"init":              runInit,
		"config":            func(_ context.Context, e *Env, args []string) error { return runConfig(e, args) },
		"instructions":      runInstructions,
		"hook":              func(ctx context.Context, e *Env, args []string) error { return exitCode(runHook(ctx, e, args)) },
		"turn":              func(ctx context.Context, e *Env, args []string) error { return exitCode(runTurn(ctx, e, args)) },
		"probe":             runProbe,
		"eval-instructions": runEvalInstructions,
		"eval-correlation":  runEvalCorrelation,
		"profile":           runProfile,
		"brief":             runBrief,
		"install":           runInstall,
		"trust":             runTrust,
		"uninstall":         runUninstall,
		"serve":             runServe,
		"store":             runStore,
		"app":               runApp,
		"pause":             func(ctx context.Context, e *Env, args []string) error { return runPause(ctx, e, true, args) },
		"resume":            func(ctx context.Context, e *Env, args []string) error { return runPause(ctx, e, false, args) },
		"open":              runOpen,
		"explore":           runExplore,
		"slack":             runSlack,
		"needs":             runNeeds,
		"task":              runTask,
		"draft":             runDraftCommand,
		"version":           version,
		"--version":         version,
		"-v":                version,
		"help":              help,
		"--help":            help,
		"-h":                help,
	}
	for _, name := range []string{"mute", "unmute", "remove", "track", "untrack"} {
		out[name] = prAction(name)
	}
	return out
}

// launchPolicy is the policy of a session of the round's manifest under
// opts. It is built before a manager is chosen: what it needs decides which
// manager may launch the session.
func (e *Env) launchPolicy(ctx context.Context, cfg config.Config, opts roundOptions) turns.Policy {
	policy := policies[cmp.Or(opts.policy, policyRound)](e, opts.intent, e.controlSurface(cfg))
	// An untrusted pull request's checkout settings are its author's: they never load.
	policy.UserSettingsOnly = !cfg.ProjectSettingsFor(string(opts.intent), prFacts(opts.pr)) || opts.pr != nil && !opts.trusted
	return policy
}

// needs is what a session of agent a under p and cfg's home asks of the
// manager that launches it.
func needs(a turns.Agent, cfg config.Config, p turns.Policy) workspace.LaunchNeeds {
	custom := cfg.AgentHome != ""
	if d, ok := a.(turns.HomeDefaulter); ok {
		custom = !d.IsDefaultHome(cfg.AgentHome)
	}
	return workspace.LaunchNeeds{UserSettingsOnly: p.UserSettingsOnly, Strict: p.Strict, NoMCP: p.NoMCP, CustomHome: custom}
}

// agentSession checks that a session of the configured agent can start in ws
// under the policy of the round's manifest and opts.trusted, the pull
// request's verdict from trusts, and returns it. The manager that owns ws must
// honor the policy: one that cannot fails the round closed.
func (e *Env) agentSession(ctx context.Context, cfg config.Config, ws wsdomain.Workspace, opts roundOptions) (turns.AgentSession, error) {
	a, err := e.agent(cfg.Agent)
	if err != nil {
		return turns.AgentSession{}, err
	}
	m, err := e.WS.For(ctx, ws)
	if err != nil {
		return turns.AgentSession{}, err
	}
	policy := e.launchPolicy(ctx, cfg, opts)
	if err := workspace.Honors(m, needs(a, cfg, policy)); err != nil {
		return turns.AgentSession{}, fmt.Errorf("%s owns %s and cannot launch this session: %w", e.displayOf([]string{m.Name()}), ws.DisplayName, err)
	}
	s := turns.AgentSession{Worktree: ws.Path, Home: cfg.AgentHome, Policy: policy, Trusted: opts.trusted}
	if err := e.preflight(ctx, a, s, m); err != nil {
		return turns.AgentSession{}, err
	}
	return s, nil
}

// chooseManager is the first of cfg's managers, in its order, that is enabled
// and available, hosts cfg's agent and honors the launch policy of a round of
// opts; with none, it fails closed and says why each one cannot.
func (e *Env) chooseManager(ctx context.Context, cfg config.Config, opts roundOptions) (workspace.Manager, error) {
	a, err := e.agent(cfg.Agent)
	if err != nil {
		return nil, err
	}
	n := needs(a, cfg, e.launchPolicy(ctx, cfg, opts))
	var why []string
	for _, name := range cfg.WorkspaceManagers {
		m, ok := e.WS.Named(name)
		if !ok {
			why = append(why, name+": not enabled")
			continue
		}
		if no := e.cannotHost(ctx, cfg, m, n); no != "" {
			why = append(why, name+": "+no)
			continue
		}
		e.fellThrough(name, why)
		return m, nil
	}
	return nil, fmt.Errorf("no workspace manager can launch this session (%s)", strings.Join(why, "; "))
}

// cannotHost says why m cannot launch a session of cfg's agent with needs n,
// "" when it can.
func (e *Env) cannotHost(ctx context.Context, cfg config.Config, m workspace.Manager, n workspace.LaunchNeeds) string {
	if k, ok := e.managers()[m.Name()]; ok && k.Available != nil {
		if err := k.Available(ctx); err != nil {
			return err.Error()
		}
	}
	if err := m.Reachable(ctx); err != nil {
		return "not running"
	}
	if !m.Hosts(cfg.Agent) {
		return "does not run " + cfg.Agent
	}
	if err := workspace.Honors(m, n); err != nil {
		return err.Error()
	}
	return ""
}

// fellThrough logs that name launches the session because the managers before
// it could not, for why.
func (e *Env) fellThrough(name string, why []string) {
	if len(why) > 0 {
		fmt.Fprintf(e.Err, "%s %s launches this session (%s)\n", e.stamp(), e.displayOf([]string{name}), strings.Join(why, "; "))
	}
}

// hostOf is the row of the worktree ws whose manager launches a round's new
// session: its owner's when the owner can, else, by priority, that of another
// manager listing the worktree that can, linked to ws's pull request. With
// none, it is ws: the owner may still launch it, as Claude Desktop starts its
// app, and fails the round closed on a launch policy it cannot honor.
func (e *Env) hostOf(ctx context.Context, cfg config.Config, ws wsdomain.Workspace, opts roundOptions) (wsdomain.Workspace, error) {
	owner, err := e.WS.For(ctx, ws)
	if err != nil {
		return ws, err
	}
	a, err := e.agent(cfg.Agent)
	if err != nil {
		return ws, err
	}
	n := needs(a, cfg, e.launchPolicy(ctx, cfg, opts))
	no := e.cannotHost(ctx, cfg, owner, n)
	if no == "" || ws.Path == "" {
		return ws, nil
	}
	why := []string{owner.Name() + ": " + no}
	for _, w := range e.WS.Listings(ctx, ws.Path) {
		m, ok := e.WS.Named(w.Manager)
		if !ok || m.Name() == owner.Name() {
			continue
		}
		w.LinkedPR = cmp.Or(w.LinkedPR, ws.LinkedPR)
		if no := e.cannotHost(ctx, cfg, m, n); no != "" {
			why = append(why, m.Name()+": "+no)
			continue
		}
		e.fellThrough(m.Name(), why)
		return w, nil
	}
	return ws, nil
}

// preflight runs the agent's preflight and names the command that fixes an
// untrusted worktree; m is the manager that will launch the session.
func (e *Env) preflight(ctx context.Context, a turns.Agent, s turns.AgentSession, m workspace.Manager) error {
	if t, ok := workspace.Capability[workspace.LaunchTruster](m); ok {
		s.TrustedAtLaunch = t.TrustsAtLaunch(a.Name(), s.Home)
	}
	err := a.Preflight(ctx, s)
	var untrusted *turns.UntrustedError
	if errors.As(err, &untrusted) {
		untrusted.Fix = e.trustCommand(untrusted.Home, cmp.Or(untrusted.Root, untrusted.Folder))
	}
	return err
}

func (e *Env) trustCommand(home, folder string) string {
	return setup.TrustCommand(e.loopCommand(), home, folder)
}

// usageError is a command called with arguments it does not take; it exits 2.
type usageError struct{ usage, why string }

func (u usageError) Error() string {
	if u.why == "" {
		return u.usage
	}
	return u.why + "\n" + u.usage
}
