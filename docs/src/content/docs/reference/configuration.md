---
title: Configuration
description: Every key of config.toml, with its default.
---

The configuration is `$XDG_CONFIG_HOME/{{name}}/config.toml`, by default `~/.config/{{name}}/config.toml`, a [TOML](https://toml.io) file like the profile's manifests; `#` starts a comment. Every key is optional; a key the loop does not read is an error that names it, and a close key when one exists, and `{{command}} doctor` reports it. A value of the wrong kind, or outside its set, is refused the same way: a duration or a date written without quotes, a number where a string goes, `inf` or `nan`. A key left out keeps its default. A former `config.json` is not read; when it is the only file, every command that loads the configuration fails, naming `config.toml`. `{{command}} config get <key>` prints the effective value of one, defaults included (`sweep.fast` for a nested key). `{{command}} config set <key> <value>` writes one key, keeping the file's comments and layout, and `{{command}} config unset <key>` removes one, or a whole table (`workflows.<name>`); a table an unset leaves with no key, comment or sub-table loses its header too, so an unset undoes a set. Set refuses a key no setting reads, a `workflows.<name>` key whose name is none of the profile's workflows (`{{command}} doctor` lists them) nor a disabled plugin's, which can be switched before the plugin is enabled, and a result the loop would refuse; unset removes any key, one no setting reads too, and refuses only a result that would no longer load. Each keeps the previous file as `config.toml.loop-<stamp>.bak`.

The daemon reads the file when it starts. It follows a change of `profile`, `ui.locale` and `workflows.<name>.enabled` live, the keys its stale warning lists; any other change takes effect after a restart of the daemon, and until then the daemon reports its configuration as stale. The `window` keys are the app's: a change applies when the app restarts, and the daemon does not report it. Durations are strings: `"2d"`, `"36h"`, `"90m"` or `"60s"`. `{{command}} profile schema --config` prints the file's JSON Schema, for an editor whose TOML support reads one.

## Settings

A plugin's settings live under its id (`github`, `slack`), and `<id>.enabled` switches it, read at start. `workflows.<name>` overlays a workflow's manifest field by field, as [Tune workflows](/guides/workflows/) shows; its `gates.approval` takes `mode`, `window` and `rule`, a list of tables with `when`, `mode` and `window` (`[[workflows.<name>.gates.approval.rule]]`), for every gate the workflow opens, a rule for the kinds its `when` pins `gate.kind` to: a `rule` list replaces the manifest's rules and `[]` clears them, a key left out keeps the manifest's, and a block that does not merge with the manifest's is named by `doctor`. `intents.<name>.project_settings.when` is a predicate over the turn [facts](/reference/facts/#intent-facts) of the session's unit, such as a pull request's, where the intent's sessions load the checkout's own agent settings (`.claude/`, `.mcp.json`, `CLAUDE.md`); elsewhere they start with your settings alone, and an intent it does not name loads them; see [Review](/guides/review/#the-checkouts-own-agent-settings). Unless the table says otherwise, `workspace_managers` is `["claude-desktop", "orca"]` and `agent` is `"claude"`.

### Agent and workspaces

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `profile` | string |  | The user profile layered over the bundled one: a name under the profiles directory, or a path; an intent's profile names an intent. |
| `agent` | string |  | The agent the sessions run. |
| `agent_home` | string |  | The agent's own configuration directory; empty is the agent's default. |
| `agent_models` | table by name |  | Per agent, a model name for each model tier. |
| `agent_models.&lt;name&gt;` | table by name |  | One agent's models by tier. |
| `agent_models.&lt;name&gt;.&lt;name&gt;` | string |  | The agent's model name for the tier. |
| `projects_dir` | string |  | Where review clones a repository the workspace manager does not know yet. |
| `workspace_managers` | list of strings |  | The enabled workspace managers, in the order a new worktree picks them. |
| `intents` | table by name |  | Each intent's settings, by intent name. |
| `intents.&lt;name&gt;` | table |  | One intent's settings. |
| `intents.&lt;name&gt;.project_settings` | table |  | Where the intent's sessions load the checkout's own agent settings. |
| `intents.&lt;name&gt;.project_settings.when` | predicate |  | Where the intent's sessions load the checkout's settings; elsewhere they start without them. |

### Projects

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `projects[]` | table |  | Settings for the pull requests and the work of matching repositories; the first match wins. |
| `projects[].match` | string |  | An owner/repo pattern, such as acme/* or acme/api. |
| `projects[].projects_dir` | string |  | The project's projects_dir. |
| `projects[].agent` | string |  | The agent the project's sessions run. |
| `projects[].agent_home` | string |  | The project's agent_home. |
| `projects[].workspace_managers` | list of strings |  | The managers a new worktree of the project picks from, in order. |
| `projects[].trust_clones` | bool |  | Trusts a repository of the project in the agent home at the moment the loop clones it, so its settings and hooks run as you; the match must name its owner, such as acme/*. |
| `projects[].github` | table |  | The GitHub settings the project overrides. |
| `projects[].github.trusted_authors` | list of strings |  | The project's plugins.github.trusted_authors. |
| `projects[].github.followups_without_workspace` | bool |  | The project's plugins.github.followups_without_workspace. |
| `projects[].github.address_without_workspace` | bool |  | The project's plugins.github.address_without_workspace. |

### Placement

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `placement[]` | table |  | The rules that place units; the first match wins. |
| `placement[].match` | string |  | The units the rule places. |
| `placement[].repo` | string |  | The repository their work checks out. |
| `placement[].checkout` | string |  | The branch their work checks out. |
| `placement[].role` | one of `review`, `author`, `work` |  | The role of their workspace. |
| `placement[].shared` | bool |  | The units share one workspace. |

### Plugins

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins` | table |  | Each plugin's table, by id: its switch, its trust and its settings. |
| `plugins.&lt;name&gt;` | table |  | A plugin's table; the keys besides enabled and trust are the plugin's own, which only it reads. |
| `plugins.&lt;name&gt;.enabled` | bool |  | Switches the plugin; left out, it is on. |
| `plugins.&lt;name&gt;.trust` | one of `path` |  | path runs the plugin's binary whatever its checksum; left out, a bundled plugin runs only with the checksum its install recorded, and any other plugin does not run. Only you write it. |
| `plugins.&lt;name&gt;.&lt;name&gt;` | string or list |  | A key of the plugin's own. |

### GitHub

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.github` | table |  | The GitHub plugin's settings. |
| `plugins.github.enabled` | bool |  | Switches the GitHub plugin; left out, it is on. |
| `plugins.github.trust` | one of `path` |  | path runs the GitHub plugin's binary whatever its checksum; left out, it runs only with the checksum its install recorded. |
| `plugins.github.review_prefix` | string | `REVIEW ` | The prefix of a review workspace's name. |
| `plugins.github.automated_reviewers` | list of strings |  | Logins of review bots whose reviews count as automated. |
| `plugins.github.owners` | list of strings |  | The GitHub owners automated follow-ups run on; empty is every owner the workspace manager knows. |
| `plugins.github.trusted_authors` | list of strings |  | Logins whose pull requests pass the author association check of automated rounds. |
| `plugins.github.followups_without_workspace` | bool | `false` | A follow-up review recreates the review workspace the user deleted; off, the sweep only logs it. |
| `plugins.github.address_without_workspace` | bool | `false` | An address round creates its author workspace when it has none; off, the sweep only records it. |
| `plugins.github.rate_limit_fraction` | number | `0.5` | The share of the GitHub rate limit the sweeps may spend, a number between 0 and 1. |
| `plugins.github.gates` | table |  | The gates the plugin's own rules open. |
| `plugins.github.gates.approval` | table |  | Their approval; left out, the default gates.toml gives a draft gate. |
| `plugins.github.gates.approval.mode` | one of `wait`, `delay`, `send`, `dry_run`, `run` |  | The approval mode. |
| `plugins.github.gates.approval.window` | duration |  | How long a delay waits before the gate's consequence; only with mode delay. |

### GitHub address rounds

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.github.address_reviews` | bool | `true` | Someone's review of a pull request you develop starts an address round. |
| `plugins.github.address_skip_reviewers` | list of strings |  | Logins whose reviews never start an address round. |
| `plugins.github.address_checks` | bool | `true` | Failing checks on the head of a pull request you develop start an address round. |
| `plugins.github.ignore_checks` | list of strings |  | Checks whose failure never starts an address round. |
| `plugins.github.address_conflicts` | bool | `true` | A pull request you develop that conflicts with its base past the conflict window starts an address round. |

### GitHub scope, stalls and nudges

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.github.scope` | table |  | Whose pull requests the GitHub plugin follows. |
| `plugins.github.scope.people` | list of strings |  | Logins whose pull requests it follows. |
| `plugins.github.scope.teams` | list of strings |  | Teams whose pull requests it follows. |
| `plugins.github.scope.repos` | list of strings |  | Repositories whose pull requests it follows. |
| `plugins.github.scope.watch` | list of strings |  | Logins whose pull requests, as author or requested reviewer, it follows. |
| `plugins.github.stalled` | table |  | When a pull request counts as stalled. |
| `plugins.github.stalled.review` | duration | `2d` | Waiting on a review for this long. |
| `plugins.github.stalled.reply` | duration | `1d` | Waiting on a reply for this long. |
| `plugins.github.stalled.merge` | duration | `1d` | Approved and unmerged for this long. |
| `plugins.github.nudge` | table |  | The nudges on pull requests. |
| `plugins.github.nudge.silent_days` | integer | `30` | Calendar days of silence on a pull request before a nudge is due; workflows read it as config.plugins.github.nudge.silent_days. |

### Slack

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.slack` | table |  | The Slack plugin's settings; no secret lives here. |
| `plugins.slack.enabled` | bool |  | Switches the Slack plugin; left out, it is on. |
| `plugins.slack.trust` | one of `path` |  | path runs the Slack plugin's binary whatever its checksum; left out, it runs only with the checksum its install recorded. |
| `plugins.slack.client_id` | string |  | The Slack app's client id; empty leaves Slack unconfigured. |
| `plugins.slack.redirect_port` | integer |  | The login callback port registered in the Slack app; 0 is 53682. |
| `plugins.slack.keychain_service` | string |  | The name of the Keychain items; empty is the brand's. |
| `plugins.slack.post_allowlist` | list of strings |  | When not empty, the only channel ids, or user ids naming the DM with that user, a post may go to. |
| `plugins.slack.request_log` | bool | `false` | Logs one line per Slack call: method and HTTP status. |
| `plugins.slack.ended_after` | duration | `7d` | How long a Slack unit stays quiet, its newest stored message that old, before the plugin says it has ended (slack.ended). |
| `plugins.slack.turns` | table |  | What a turn on a Slack unit reads. |
| `plugins.slack.turns.max_chars` | integer |  | The characters of the unit's messages rendered into the instructions; 0 is 30000. |
| `plugins.slack.gates` | table |  | The gates the plugin's own rules open. |
| `plugins.slack.gates.approval` | table |  | Their approval; left out, the default gates.toml gives a draft gate. |
| `plugins.slack.gates.approval.mode` | one of `wait`, `delay`, `send`, `dry_run`, `run` |  | The approval mode. |
| `plugins.slack.gates.approval.window` | duration |  | How long a delay waits before the gate's consequence; only with mode delay. |

### Slack ingest

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.slack.ingest` | table |  | What the Slack plugin admits and how it listens. |
| `plugins.slack.ingest.terms` | list of strings |  | A message that holds one of them as a word, in any case, is admitted. |
| `plugins.slack.ingest.allow_apps` | list of strings |  | Bot ids (B...) or app ids (A...) whose messages are admitted. |
| `plugins.slack.ingest.deny_apps` | list of strings |  | Bot ids (B...) or app ids (A...) whose messages are not. |
| `plugins.slack.ingest.socket` | bool |  | Listens on a socket; left out, it does. |
| `plugins.slack.ingest.since` | string |  | The first start's backfill date, YYYY-MM-DD; empty is 7 days back. |

### Slack extraction

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `plugins.slack.extraction` | table |  | The extraction job; a zero value keeps its default. |
| `plugins.slack.extraction.enabled` | bool |  | Switches the extraction job; left out, it is on. |
| `plugins.slack.extraction.tier` | one of `fast`, `balanced`, `frontier` |  | Its model tier; left out, balanced. |
| `plugins.slack.extraction.language` | string |  | The language the extraction writes in; empty is English. |
| `plugins.slack.extraction.per_call_usd` | number |  | What one extraction call may cost, in USD; 0 is 0.30. |
| `plugins.slack.extraction.per_day_usd` | number |  | What extraction may cost in a day, in USD; 0 is 30. |
| `plugins.slack.extraction.per_day` | integer |  | Extraction calls per day; 0 is 500. |
| `plugins.slack.extraction.quiet` | duration |  | How long a unit stays unchanged before it runs; empty is 90s. |
| `plugins.slack.extraction.max_wait` | duration |  | The longest delay of a unit's oldest change; empty is 10m. |
| `plugins.slack.extraction.window_chars` | integer |  | The characters of conversation one call reads; 0 is 40000. |
| `plugins.slack.extraction.max_failures` | integer |  | Failed calls in a row after which the job gives up on a unit until its next change; 0 is 3. |
| `plugins.slack.extraction.context_messages` | integer |  | The read-only messages shown before a DM's window; 0 is 10, -1 turns them off. |
| `plugins.slack.extraction.context_chars` | integer |  | The characters of those messages; 0 is 4000, -1 turns them off. |
| `plugins.slack.extraction.escalate_over_chars` | integer |  | A unit whose rendered conversation is longer goes to the frontier tier; 0 or -1 is off. |

### Workflow overrides

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `workflows` | table by name |  | Overrides of each workflow's manifest, by workflow name. |
| `workflows.&lt;name&gt;` | table |  | One workflow's overrides. |
| `workflows.&lt;name&gt;.enabled` | bool |  | Switches the workflow; left out, it is on. Off, it proposes no draft, and the drafts it holds stay. |
| `workflows.&lt;name&gt;.observe` | bool |  | Plans the workflow's items pending, for you to run; left out, the manifest's. |
| `workflows.&lt;name&gt;.only_when` | predicate |  | A condition ANDed with the workflow's when. |

### Workflow gate approval

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `workflows.&lt;name&gt;.gates` | table |  | The gates the workflow opens: its runs' plan gates, its drafts', its turns' drafts' and its gate.open steps'. |
| `workflows.&lt;name&gt;.gates.approval` | table |  | The approval of the workflow's gates, a rule for the kinds its when pins gate.kind to, over the manifest's field by field. |
| `workflows.&lt;name&gt;.gates.approval.mode` | one of `wait`, `delay`, `send`, `dry_run`, `run` |  | The mode when no rule matches; left out, the manifest's. |
| `workflows.&lt;name&gt;.gates.approval.window` | duration |  | How long a delay waits before it goes; only with mode delay. |
| `workflows.&lt;name&gt;.gates.approval.rule[]` | table |  | Rules tried in order before the mode, the first match wins; set, they replace the manifest's, and [] clears them. |
| `workflows.&lt;name&gt;.gates.approval.rule[].when` | predicate |  | When the rule applies. |
| `workflows.&lt;name&gt;.gates.approval.rule[].mode` | one of `wait`, `delay`, `send`, `dry_run`, `run` |  | The rule's mode. |
| `workflows.&lt;name&gt;.gates.approval.rule[].window` | duration |  | The rule's delay; only with mode delay. |

### Turns and headless calls

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `turns` | table |  | The automated turn budgets. |
| `turns.per_day` | integer | `20` | Automated turns per day, all workflows together, on units whose plugin keeps no per-unit count (every provider but GitHub today). |
| `turns.no_start_wait` | duration | `2h` | How long a round whose session never showed the MCP tool, with no question on its screen, waits before a sweep starts it again. |
| `turns.blind_block_wait` | duration | `1d` | How long a round blocked on the agent's question waits when its terminal's own agent home cannot be read for the answer. |
| `turns.per_unit_per_day` | integer | `5` | Automated turns on one unit per local day, on units whose plugin keeps a per-unit count (GitHub today); every automated turn spends one, whatever its intent declares, and a turn by hand none. |
| `headless` | table |  | The headless turns' caps; a cost of zero leaves it uncapped. |
| `headless.tier` | one of `fast`, `balanced`, `frontier` | `balanced` | The model tier of their calls. |
| `headless.per_call_usd` | number | `0.5` | What one call may cost, in USD. |
| `headless.per_day_usd` | number | `5` | What they may cost in a day, in USD. |
| `brief` | table |  | The brief: one headless call that previews each unit. |
| `brief.enabled` | bool | `false` | Briefs each unit. |
| `brief.tier` | one of `fast`, `balanced`, `frontier` | `fast` | The brief's model tier. |
| `brief.max_input_bytes` | integer | `60000` | The most bytes of input a brief reads, between 1000 and 200000. |
| `classify` | table |  | The classify step. |
| `classify.per_day` | integer | `50` | Classify calls per day. |

### Drafts and notifications

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `drafts` | table |  | The settings every proposer's drafts share. |
| `drafts.repeat_after` | duration | `7d` | The default repeat_after a config.drafts.repeat_after reference reads, and the plugin rules' delay before they propose a settled draft's key again. |
| `drafts.stale_after_days` | integer | `20` | Working days after the newest ask of a draft's items (draft.items_age_days) past which the bundled Slack nudges and owner questions no longer propose it; 0 never stops them. |
| `drafts.ignored_reactions` | list of strings |  | The emoji that are no move of whom a draft is to, such as an acknowledgement, so draft.people_reacted_at leaves them out; by default eyes. |
| `notifications` | table |  | The notifications. |
| `notifications.digest_at` | string | `09:00` | The local HH:MM of the daily digest; empty for none. |

### Window

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `window` | table |  | The app's own window on macOS, which the app reads when it starts. |
| `window.enabled` | bool | `true` | Show the cockpit in the app's own window on macOS; false opens it in the browser. |
| `window.hotkey` | string | `ctrl+option+space` | The global shortcut that opens the omnibox panel, such as cmd+shift+space; empty for none. |
| `window.float` | one of `on`, `off` | `off` | on shows the floating widget, which carries what waits on you: no Needs you banner of what it shows posts while it is hidden for a while, or shown with a page that has loaded; they post while it is off, and while a shown widget's page has not loaded once a few seconds have passed since it was asked to. Needs the app's own window. |
| `window.float_hotkey` | string | `cmd+option+.` | The global shortcut that hides the floating widget until something new arrives, and shows it again, such as cmd+shift+j; empty for none. Bound only while window.float is on. The default leaves out ctrl+option, VoiceOver's modifier. |
| `window.float_morning` | string | `09:00` | The local HH:MM at which Hide until tomorrow shows the floating widget again. |
| `window.float_filter` | string |  | The filter the floating widget starts with until you set one in its panel: a lens query as the cockpit's (source:github, @context, asked-by:&lt;name&gt;, free words). The widget counts, peeks at and comes back for only what it shows, and a Needs you banner of what it leaves out still posts. |
| `window.float_over_full_screen` | bool | `false` | The floating widget shows over a full-screen app or a presentation too; off, it stays off a full-screen space. |

### Units and tasks

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `items` | table |  | The items. |
| `items.heat` | table |  | How long a unit stays warm. |
| `items.heat.warm_for` | duration |  | How long a unit stays warm after its last item resolved; left out, the heat reader's default. |
| `tasks` | table |  | The tasks' settings. |
| `tasks.stale_waiting_days` | integer | `2` | Working days after which a waiting task goes stale. |
| `tasks.areas` | list of strings |  | The areas a task is offered. |
| `tasks.contexts` | list of strings |  | The contexts a task is offered. |
| `tasks.candidate_window` | duration | `14d` | How far apart two tasks' creations may be for task.candidates to pair them. |
| `tasks.candidate_cap` | integer | `5` | The most tasks task.candidates lists; 0 lists none, so no correlation runs. |

### Cleanup

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `cleanup` | table |  | The thresholds of the session and workspace cleanup workflows. |
| `cleanup.idle` | duration | `2h` | How long a finished session stays idle before it closes. |
| `cleanup.asked_idle` | duration | `4h` | How long a session that asked you stays idle before it closes. |
| `cleanup.workspace_grace` | duration | `1d` | How long, in working time, a workspace stays after its unit finished. |
| `cleanup.manual_idle` | duration | `1d` | How long a session you started stays idle before it closes. |
| `cleanup.stale_workspace` | duration | `14d` | How long an untouched workspace stays. |
| `cleanup.orphan_hold` | duration | `1d` | How long the close of a dormant session waits while its process lingers orphaned, the app showing some terminal throughout, before it closes the session's record anyway; it ends no process. |
| `cleanup.disposable` | list of strings |  | Ignored files and directories a tool recreates, so removing a workspace that holds them loses nothing. |

### Retired

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `dossiers` | retired, not read |  | Retired: the task dossiers are gone, and a config that still sets the table loads. |
| `dossiers.archive_after` | retired, not read |  | Retired. |
| `dossiers.purge_after` | retired, not read |  | Retired. |
| `dossiers.soft_cap_mb` | retired, not read |  | Retired. |
| `dossiers.total_cap_mb` | retired, not read |  | Retired. |
| `dossiers.max_file_mb` | retired, not read |  | Retired. |
| `dossiers.compact_at_kb` | retired, not read |  | Retired. |

### Interface

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `ui` | table |  | The interface. |
| `ui.locale` | string |  | The interface language, a BCP 47 tag such as pt-BR; empty follows the system's preferred languages. Applies without a restart. |

### Daemon

| Setting | Kind | Default | Meaning |
|---|---|---|---|
| `sweep` | table |  | How often the sweeps run. |
| `sweep.fast` | duration | `2m` | The fast sweep's interval. |
| `sweep.slow` | duration | `1h` | The slow sweep's interval. |
| `http` | table |  | The daemon's web cockpit. |
| `http.port` | integer | `0` | The cockpit's port; 0 is none. |
| `mcp` | table |  | The daemon's MCP endpoint, which agent homes register. |
| `mcp.port` | integer | `47800` | The MCP endpoint's port. |
| `views` | table by name |  | Each view sink's own settings, by sink. |
| `views.&lt;name&gt;` | table |  | One sink's settings. |
| `views.&lt;name&gt;.columns` | table by name |  | The sink's column for each status: working, working-fallback, needs-me, reviewed, ready, in-progress, in-review, completed. |
| `views.&lt;name&gt;.columns.&lt;name&gt;` | string |  | The column of the status. |

### `projects`

```toml
[[projects]]
match = "me/*"
agent_home = "~/.claude-personal"
projects_dir = "~/projects/oss"

[[projects]]
match = "acme/api"
github.address_without_workspace = true
```

`match` is `owner/repo` or a glob such as `owner/*`, case-insensitive; the first match wins. An entry may set `projects_dir`, `workspace_managers` (replaces the top-level list), `agent`, `agent_home`, and under `github` the project's `trusted_authors` (replaces the top-level list), `followups_without_workspace` and `address_without_workspace`. Empty fields keep the top-level value. What your profile says for those repositories goes in its `organization=` and `repo=` blocks.

### `workspace_managers`

```toml
workspace_managers = ["claude-desktop", "orca"]

[[projects]]
match = "acme/*"
workspace_managers = ["orca"] # replaces the top-level list
```

{{name}} serves every listed manager at once: it reads their worktrees and sessions and acts on each worktree through its owner. The order matters only for a new worktree, which goes to the first manager that is

- enabled: listed here, or in the matching `projects` entry;
- available: installed and reachable;
- able to host the project's `agent`;
- able to honor the session's launch policy.

Orca honors every launch policy. Claude Desktop honors a session that loads the checkout's project settings, uses the default agent home, and adds allows and denies, which {{name}} writes into the worktree's `.claude/settings.local.json`. A session that needs your user settings alone (where `intents.<name>.project_settings.when` does not hold for its intent, and always for a pull request that fails the trust check, whose checkout settings are its author's), a strict or MCP-free session, or a non-default `agent_home` falls through to the next manager. When no manager can launch it, the round fails closed and names each manager's reason. `{{command}} doctor` reports whether each manager is available and reachable (one unreachable manager is a note, all of them unreachable is a failure) and a `launch <intent>` check for each intent no enabled manager can launch.

An empty list is an error. The old `workspace_manager` key is refused; list the manager in `workspace_managers` instead.

## Board

Only Orca has a board. A workspace Claude Desktop owns has no card; its state shows in the cockpit, the terminal client and the menu bar.

`views.orca.columns` maps a status to a column: `working` (while a review round runs, `reviewing` by default), `working-fallback` (when the board has no `working` column, `in-review`), `needs-me` (an agent asked or stopped), `reviewed` (a review published without approving), `ready` (your approved, green pull request, `ready-to-merge`), and the author statuses `in-progress`, `in-review` and `completed`. See [board columns](/concepts/board/).

### `placement`

```toml
[[placement]]
match = "slack:T000/C000/*"
repo = "acme/api"
checkout = "main"
role = "work"
```

The first rule whose `match`, a glob over `<provider>:<key>`, matches gives the repository, the checkout (`""` for a new worktree, `main`, or a path), the role and whether the workspace is `shared` by several units. A unit no rule, hint or provider default places, such as a Slack DM, runs its sessions in `<state>/neutral`, an empty repository with no project checked out.

## Example

```toml
projects_dir = "~/projects"
profile = "mine"

[plugins.github]
trusted_authors = ["github-actions[bot]"]

[plugins.github.scope]
teams = ["acme/backend"]
repos = ["acme/api"]

[brief]
enabled = true

# cleanup removes these workspaces once their plans read right
[workflows]
workspace-review-finished.observe = false
workspace-author-finished.observe = false

[[projects]]
match = "me/*"
agent_home = "~/.claude-personal"
```
