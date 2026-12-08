---
title: Commands
description: Every command of the CLI, generated from its help.
---

Every command but `doctor`'s local checks, `install`, `uninstall`, `config` and `app install` talks to the daemon. Run `{{command}} --help` for the same list, including the commands of the intents your profile adds, and `{{command}} <command> --help` for one command's help.

## Get started

### init

Set up from zero: config, agent homes, the app.

```sh
{{command}} init [flags]
```

Check the prerequisites, write the config, log in to Slack, install into the agent homes and the app, then run doctor. At a terminal it asks for each answer; elsewhere every answer comes from the flags.

| Flag | Description |
| --- | --- |
| `--projects-dir <dir>` | Where review clones a repository the workspace manager does not know |
| `--agent <name>` | The coding agent that runs the turns |
| `--scope-repo <owner/repo>` | A repository to follow; repeatable |
| `--scope-team <org/slug>` | A team whose review requests and pull requests to follow; repeatable |
| `--scope-person <login>` | A login whose pull requests to follow; repeatable |
| `--profile <dir>` | A personal profile directory, created with example blocks when absent |
| `--profile-default` | Use the bundled profile alone |
| `--slack-client-id <id>` | The client id of your Slack app |
| `--skip-slack` | Leave Slack as it is |
| `--no-install` | Install into neither the agent homes nor the app |
| `--yes` | Say yes to every confirmation: overwrite the config, install, app install |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} init
{{command}} init --scope-repo acme/api --profile-default --skip-slack --yes
```

See [Set up with init](/getting-started/init/).

### doctor

Diagnose the setup without changing anything.

```sh
{{command}} doctor [--git] [--color auto|always|never]
{{command}} doctor --load [--json] [--color auto|always|never]
```

Check the prerequisites, the config, the agent homes, the profile and the daemon, and print the command that fixes each problem. The checks of {{name}}'s state ask the daemon. With `--load`, print what the daemon spent since it started instead.

| Flag | Description |
| --- | --- |
| `--git` | Also check git access live with an ls-remote, as the daemon would run it |
| `--load` | The calls, spawns and points by resource of every job, route and loop since the daemon started |
| `--json` | With `--load`, print the report as JSON |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} doctor
{{command}} doctor --load
```

See [Troubleshooting](/guides/troubleshooting/).

## Pull requests

### act

Resolve a unit's open items, replies as drafts.

```sh
{{command}} act <url|ref|permalink|slack:key> [guidance...]
```

Act on the open items of a unit without touching its code: settle what you can and draft the replies it needs for you to post; Address works on the code of a pull request you develop. The target is a pull request URL, a Slack message ref (&lt;conversation&gt;/&lt;ts&gt;) or permalink, or &lt;provider&gt;:&lt;key&gt; of a unit the intent serves; words after it are guidance for the turn.

Examples:

```sh
{{command}} act https://github.com/acme/api/pull/7
{{command}} act https://acme.slack.com/archives/C0123/p1700000000000100 say we ship Friday
```

See [Tasks and views](/concepts/tasks/).

### address

Triage the reviews and failing checks of yours.

```sh
{{command}} address <url> [--self-review] [--take-over] [--no-wait] [--no-brief] [guidance...]
```

Triage the reviews and failing checks of a pull request you develop, in its workspace, changing its code where they call for it; Act only settles open items and drafts replies. The target is a pull request URL; words after it are guidance for the turn. It runs as an intake this command follows; Ctrl-C stops following, not the intake.

| Flag | Description |
| --- | --- |
| `--self-review` | Reviews the change with the review profile first, against the guidance as its plan, and fixes what it finds; nothing of that review is published |
| `--take-over` | Takes it over first |
| `--no-wait` | Print the intake's number instead of following it |
| `--no-brief` | Start the round without its brief |

Examples:

```sh
{{command}} address https://github.com/acme/api/pull/7
{{command}} address --self-review https://github.com/acme/api/pull/7 the plan is in the description
```

See [Address reviews on your pull request](/guides/address/).

### chat

Talk with an agent about a task.

```sh
{{command}} chat <task:key> [--repo <repo>] [--manager <name>] [--parent <worktree>] [guidance...]
```

Talk with an agent about a task: in the task's last session when it can resume, else in a new one, in a worktree of the task's repository or with no checkout. The target is task:&lt;id&gt;; words after it are guidance for the turn.

| Flag | Description |
| --- | --- |
| `--repo <repo>` | Owner/name of the repository to work in; without it the session has no checkout |
| `--manager <name>` | The workspace manager that creates the worktree, instead of the configured ones |
| `--parent <worktree>` | The worktree the new one goes under, where its manager keeps parents; the one the command runs in by default |

Examples:

```sh
{{command}} chat task:t-3f9a2c4b5d6e7f80 what is left before we can ship this?
```

See [Tasks and views](/concepts/tasks/).

### nudge

Ask whoever it waits on for the next step.

```sh
{{command}} nudge <url> [guidance...]
```

Ask whoever the pull request waits on for the next step, in a comment; guidance is the topic. The target is a pull request URL; words after it are guidance for the turn.

Examples:

```sh
{{command}} nudge https://github.com/acme/api/pull/7
{{command}} nudge https://github.com/acme/api/pull/7 the release is on Friday
```

See [Nudge whoever a pull request waits on](/guides/nudge/).

### review

Review someone else's pull request in its own worktree.

```sh
{{command}} review <url> [--no-wait] [--no-brief] [guidance...]
```

Start or continue a review round on someone else's pull request, in a dedicated workspace. The target is a pull request URL; words after it are guidance for the turn. It runs as an intake this command follows; Ctrl-C stops following, not the intake.

| Flag | Description |
| --- | --- |
| `--no-wait` | Print the intake's number instead of following it |
| `--no-brief` | Start the round without its brief |

Examples:

```sh
{{command}} review https://github.com/acme/api/pull/7
{{command}} review https://github.com/acme/api/pull/7 look at the migration first
```

See [Review someone else's pull request](/guides/review/).

### start

Start new work from a brief.

```sh
{{command}} start [task:<id>] [--repo <repo>] [--manager <name>] [--parent <worktree>] [guidance...]
```

Start new work from a brief: in a fresh worktree of a repository, or with no checkout. The target is task:&lt;id&gt;, or none to capture the brief as a new task; words after it are guidance for the turn.

| Flag | Description |
| --- | --- |
| `--repo <repo>` | Owner/name of the repository to work in; without it the session has no checkout |
| `--brief-file <path>` | Read the new task's brief from a file, instead of the words after the flags |
| `--manager <name>` | The workspace manager that creates the worktree, instead of the configured ones |
| `--parent <worktree>` | The worktree the new one goes under, where its manager keeps parents; the one the command runs in by default |

Examples:

```sh
{{command}} start --repo acme/api add retries to the webhook sender; done when a failed delivery is retried three times
{{command}} start task:t-3f9a2c4b5d6e7f80 --repo acme/api
{{command}} start --repo acme/api --brief-file brief.md
```

See [Tasks and views](/concepts/tasks/).

### take-over

Make a pull request someone else opened yours.

```sh
{{command}} take-over <url>
```

Make a pull request someone else opened yours to develop: from then on {{name}} treats it as one of yours, and address works on it.

Examples:

```sh
{{command}} take-over https://github.com/acme/api/pull/7
```

See [Take over a pull request](/guides/take-over/).

### remove

Delete the workspace of a merged or closed one.

```sh
{{command}} remove <url> [--force]
```

Remove the workspace of a merged or closed pull request when nothing in it would be lost. `--force` removes it whatever it holds, for good; an open pull request's workspace stays.

| Flag | Description |
| --- | --- |
| `--force` | Remove whatever the workspace holds |

Examples:

```sh
{{command}} remove https://github.com/acme/api/pull/7
```

See [Workspaces and board columns](/concepts/board/).

## What waits on you

### status

What needs you, by view, and the tracked pull requests.

```sh
{{command}} status [--color auto|always|never]
```

List the tasks of the views the badge names, such as Needs you, Next actions and Inbox, then the pull requests you track. Piped, it prints one tab-separated line per task or pull request and view.

| Flag | Description |
| --- | --- |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} status
{{command}} status | grep next
```

See [Cockpit, terminal client and menu bar](/concepts/surfaces/).

### tui

The same views in the terminal, one-key actions.

```sh
{{command}} tui
```

The views in the terminal, the profile's and the plugins', with one-key actions on the selected task or pull request.

Examples:

```sh
{{command}} tui
```

See [Cockpit, terminal client and menu bar](/concepts/surfaces/).

### open

The cockpit, a workspace or a pull request.

```sh
{{command}} open [<pr-url> | #<route> | <cockpit-url> | {{command}}://open/#<route>]
{{command}} open [<pr-url> | #<route>] --print [--view <view>]
```

Open the workspace of a pull request in Claude Desktop or Orca, or the pull request itself when it has none. With no argument, open the cockpit; with a route (#queue=answer), a URL of this cockpit or a {{name}}:// link, open the cockpit there. The cockpit opens in the app's window when the app runs, else in the browser. With `--print`, print the cockpit URL with its token instead of opening it.

| Flag | Description |
| --- | --- |
| `--print` | Print the cockpit URL with its token instead of opening it |
| `--view <view>` | The cockpit view, by its id, such as next or inbox |

Examples:

```sh
{{command}} open
{{command}} open https://github.com/acme/api/pull/7
{{command}} open '#queue=answer'
{{command}} open {{command}}://open/#view=next
{{command}} open --print --view next
```

See [Cockpit, terminal client and menu bar](/concepts/surfaces/).

### needs

What waits on you: questions, drafts, plans and steps.

```sh
{{command}} needs [<query>] [--kind <kind>]... [--open] [--color <when>]
{{command}} needs show <ref> [--color <when>]
{{command}} needs approve <ref> [--text <markdown> --rev <n>] [--payload <json> --rev <n>] [--confirm] [--yes]
{{command}} needs answer <ref> [<option>] [--text <answer>] [--yes]
```

List Needs you, every decision that waits on you in the profile's order, the queue the cockpit, the menu bar and the floating widget show, or print one whole: what it asks, its options and the commands it takes. A query narrows it as the cockpit's lens does (source:github, @context, asked-by:&lt;name&gt;, free text), and `--kind` keeps the decisions of a kind (answer, approve-plan, send-draft, review-step, last-step, pick-someone, act); `--open` opens the cockpit on the same queue. Piped, the list is one tab-separated line per item: ref, kind, task, title, since, primary action and what it asks. An item's ref is its gate's id; a situation of a unit, which no gate decides, is &lt;kind&gt;@&lt;unit&gt;. approve resolves an item's gate with its primary action, as the cockpit's button does; a draft's shows it whole and posts once you say yes at a terminal, from an agent's shell only with `--yes` and a session you drive, whose agent asks you first, and a stale draft is refused; a failed delivery's posts it again. answer answers a question with one of its options, or your words with `--text`; an option that posts a draft shows it and asks first, as approve does.

| Flag | Description |
| --- | --- |
| `--kind <kind>` | list: keep the items of this decision kind; repeat it for more |
| `--open` | list: open the cockpit on the same queue, narrowed by one kind at most |
| `--color <when>` | list, show: auto, always or never |
| `--text <markdown>` | approve: post this text instead of the draft's; answer: your answer, after the option when one is given |
| `--payload <json>` | approve: post this payload instead of the draft's, whole |
| `--rev <n>` | approve `--text` or `--payload`: the rev of the draft you read, as needs show prints it |
| `--confirm` | approve of a failed delivery: post again a draft that may have been posted |
| `--yes` | approve, answer: go ahead without asking, after showing the draft |

Examples:

```sh
{{command}} needs
{{command}} needs source:github --kind send-draft
{{command}} needs show 412
{{command}} needs approve 412
{{command}} needs answer 398 b
{{command}} needs @ops --open
```

See [The home and decision queues](/concepts/home/).

### task

Create a task, or make this agent session a run of one.

```sh
{{command}} task new --title <title> [--brief-file <path>] [--prop <name>=<value>]... [--repo <owner/name>]
{{command}} task attach task:<id>
```

new creates a task in the Inbox and prints it as task:&lt;id&gt;: a title alone captures it. Each property is one tasks.toml declares, parsed by its type, and a value its type refuses creates nothing. attach makes the agent session it runs in, one a workspace manager started, a run of the task: the task's page lists it with its workspace, session and transcript, and what it posts or drafts lands on the task. Its turn owes no record, so the session stops as it would without {{name}}.

| Flag | Description |
| --- | --- |
| `--title <title>` | new: the task's title, one short line |
| `--brief-file <path>` | new: a file whose markdown is the task's brief |
| `--prop <name>=<value>` | new: a property of the task; repeatable |
| `--repo <owner/name>` | new: the repository the task's work runs in |

Examples:

```sh
{{command}} task new --title "Add retries to the webhook sender" --brief-file brief.md --prop priority=high --repo acme/api
{{command}} task attach task:t-3f9a2c4b5d6e7f80
```

See [Tasks and views](/concepts/tasks/).

### explore

Open pull requests of others to help on.

```sh
{{command}} explore <url|owner/repo|repo|login|@org/team|search>
```

List open pull requests of others to help on, with their size, review state, checks and your last review: one GitHub search, 30 results. A bare word is a repository you follow, else a login, else text searched in the owners of the repositories you follow.

Examples:

```sh
{{command}} explore acme/api
{{command}} explore @acme/platform
{{command}} explore flaky test
```

See [The daemon](/concepts/daemon/).

## Automation

### plan

What the workflows would do now, and why.

```sh
{{command}} plan [--workflow <name>] [--provider <id>] [--stored]
{{command}} plan --unit <url|owner/repo#n|provider:key|id>
{{command}} plan apply <id|url>...
{{command}} plan dismiss <id|url>...
```

Print what the workflows would do now, grouped by decision, with each item's id, unit as its row names it, reason, window and gain; it changes nothing. `--unit` tells why nothing happens to a unit, such as session:&lt;session-id&gt;, or to the unit of an item by the id plan printed: its items, then every workflow that gives it none, with the facts it read. apply runs pending items now, with the same guards, and dismiss drops them for good; a pull request's URL names its one pending item.

| Flag | Description |
| --- | --- |
| `--workflow <name>` | Only this workflow's items |
| `--provider <id>` | Only the units of this provider: github, session or workspace |
| `--stored` | The plan the daemon holds, of every trigger, instead of evaluating the sweep now |
| `--unit <unit>` | What every workflow decides for this unit now, a workflow that gives it no item included |

Examples:

```sh
{{command}} plan
{{command}} plan --unit acme/api#7
{{command}} plan apply https://github.com/acme/api/pull/7
```

See [Tune workflows](/guides/workflows/).

### pause/resume

Stop or restart automatic rounds.

```sh
{{command}} pause [<url>|<owner/repo>]...
{{command}} resume [<url>|<owner/repo>]...
```

Stop or restart the workflows that do not observe and the board moves on those pull requests and repositories; with none, everywhere. Workflows that observe keep planning.

Examples:

```sh
{{command}} pause
{{command}} pause acme/api
{{command}} resume https://github.com/acme/api/pull/7
```

See [The sweep and workflows](/concepts/workflows/).

### track/untrack

Follow a pull request out of scope, or stop.

```sh
{{command}} track <url>
{{command}} untrack <url>
```

Add a pull request to {{name}}, which then follows it like any in scope. untrack drops that reason; other reasons still hold it.

Examples:

```sh
{{command}} track https://github.com/acme/api/pull/7
```

See [The daemon](/concepts/daemon/).

### mute/unmute

Leave or rejoin the pending views.

```sh
{{command}} mute <url> [--until <duration> | --until-state]
{{command}} unmute <url>
```

Snooze a pull request's task, out of the pending views, for a while or until who it waits on changes: a wake on the task; unmute wakes it now.

| Flag | Description |
| --- | --- |
| `--until <duration>` | Mute for a duration such as 2d or 36h |
| `--until-state` | Mute until who the pull request waits on changes |

Examples:

```sh
{{command}} mute https://github.com/acme/api/pull/7 --until 2d
{{command}} unmute https://github.com/acme/api/pull/7
```

See [What waits for you](/concepts/approval/).

### workflows

The facts and steps a workflow can use.

```sh
{{command}} workflows facts [<provider>]
{{command}} workflows steps
```

Print the facts a workflow's predicates read, by subject, and the steps it may run. The documentation has the manifest reference.

Examples:

```sh
{{command}} workflows facts github
{{command}} workflows steps
```

See [Facts and steps](/reference/facts/).

## Profile

### profile show

The blocks that apply to a repository.

```sh
{{command}} profile show <owner/repo|url> [--intent <intent>] [--show] [--color auto|always|never]
```

List the profile's blocks per intent, their conditions and which of them apply to that repository or pull request. `--show` prints the instructions a turn there reads.

| Flag | Description |
| --- | --- |
| `--intent <intent>` | Only this intent's blocks |
| `--show` | Print the instructions a turn there would read |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} profile show acme/api
{{command}} profile show https://github.com/acme/api/pull/7 --intent review --show
```

See [Write your review profile](/guides/review-profile/).

### profile where

The block a new rule goes in.

```sh
{{command}} profile where <intent> [conditions]
```

Name the block of the profile a rule with these conditions goes in, and the blocks that join it in a turn.

| Flag | Description |
| --- | --- |
| `--<dimension> <value>` | A condition of the block, one flag per dimension: `--organization`, `--repo`, `--user`, `--team`, `--association`, `--label`, `--base`, `--stage`, `--reviewer`, `--kind`, `--size`, `--risk` |
| `--tag <key>=<value>` | A tag condition; repeatable |

Examples:

```sh
{{command}} profile where review --organization acme --repo api
```

See [Profile format](/reference/profile-blocks/).

### profile add

Add a rule to the profile.

```sh
{{command}} profile add <intent>[,<intent>...] [conditions] [flags] [-- <text>]
```

Add a rule to the block these conditions name, creating the block when it is new. It prints the diff and writes it with `--apply`; the rule's text comes after --, else from standard input.

| Flag | Description |
| --- | --- |
| `--<dimension> <value>` | A condition of the block, one flag per dimension: `--organization`, `--repo`, `--user`, `--team`, `--association`, `--label`, `--base`, `--stage`, `--reviewer`, `--kind`, `--size`, `--risk` |
| `--tag <key>=<value>` | A tag condition; repeatable |
| `--section <heading>` | The ## heading the rule goes under |
| `--title <title>` | The block's heading, for a new block |
| `--override` | The new block replaces the guidance above it |
| `--paths <glob>` | A glob a changed file must match, for a new block; repeatable |
| `--apply` | Write the change; without it, print the diff |

Examples:

```sh
{{command}} profile add review --organization acme -- Every migration needs a down step.
{{command}} profile add nudge --apply -- Keep nudges to two sentences.
```

See [Write your review profile](/guides/review-profile/).

### profile check

Load the profile and list its problems.

```sh
{{command}} profile check [<dir>] [--color auto|always|never]
```

Load the profile, the configured one or the one in &lt;dir&gt;, and list its intents, blocks and conditions. It exits 1 when anything fails to load.

| Flag | Description |
| --- | --- |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} profile check
{{command}} profile check ~/work/my-profile
```

See [Write your review profile](/guides/review-profile/).

### profile try

A review round that publishes nothing.

```sh
{{command}} profile try <url>
```

Run a review round in a throwaway worktree with the review profile and print the review it would publish. Nothing reaches the pull request.

Examples:

```sh
{{command}} profile try https://github.com/acme/api/pull/7
```

See [Write your review profile](/guides/review-profile/).

### profile schema

The JSON Schemas of the profile files, for editors.

```sh
{{command}} profile schema [--workflow|--actions|--tasks|--views|--gates|--records|--keys|--strings|--timeline|--decisions|--home|--omnibox|--config]
```

Print the JSON Schema of intent.toml, or of workflow.toml, actions.toml, tasks.toml, views.toml, gates.toml, records.toml, keys.toml or config.toml, for an editor. Every schema comes from the grammar the loaders check.

| Flag | Description |
| --- | --- |
| `--workflow` | The schema of workflow.toml |
| `--actions` | The schema of actions.toml |
| `--tasks` | The schema of tasks.toml |
| `--views` | The schema of views.toml |
| `--gates` | The schema of gates.toml |
| `--records` | The schema of records.toml |
| `--keys` | The schema of keys.toml |
| `--strings` | The schema of strings.toml |
| `--timeline` | The schema of timeline.toml |
| `--decisions` | The schema of decisions.toml |
| `--home` | The schema of home.toml |
| `--omnibox` | The schema of omnibox.toml |
| `--config` | The schema of config.toml |

Examples:

```sh
{{command}} profile schema > intent.schema.json
{{command}} profile schema --config > config.schema.json
```

See [Profile language](/reference/language/).

## Slack

### slack login/logout

Connect to Slack, or disconnect.

```sh
{{command}} slack login [--no-browser]
{{command}} slack login --app-token
{{command}} slack logout
```

Log in to Slack in the browser; it needs plugins.slack.client_id in the config. `--app-token` saves the app-level token read from standard input. logout revokes and deletes the tokens.

| Flag | Description |
| --- | --- |
| `--no-browser` | Print the login URL instead of opening the browser |
| `--app-token` | Save the app-level token read from standard input |

Examples:

```sh
{{command}} slack login
{{command}} pbpaste | {{command}} slack login --app-token
```

See [Connect Slack](/guides/slack/).

### slack status

Who you are logged in to Slack as.

```sh
{{command}} slack status
```

Show the Slack login: the team, the user, when the token expires and whether the app-level token is stored.

Examples:

```sh
{{command}} slack status
```

See [Connect Slack](/guides/slack/).

### slack send

Post as you to a thread, channel or person.

```sh
{{command}} slack send <target> <text> [--thread=false] [--broadcast] [--yes]
```

Post as you to a message, by its ref (&lt;conversation&gt;/&lt;ts&gt;) or permalink, a #channel, channel id, @handle, email or user id. A message target replies in its thread as a draft of yours on the thread, approved once you say yes, so it feeds the thread's items and shows in the Logbook. It asks first unless `--yes`.

| Flag | Description |
| --- | --- |
| `--thread=false` | Post to a message's conversation instead of its thread |
| `--broadcast` | Also send a thread reply to the conversation |
| `--yes` | Post without asking |

Examples:

```sh
{{command}} slack send '#releases' 'api 1.4 is out'
{{command}} slack send @maria 'can you look at acme/api#7?'
```

See [Connect Slack](/guides/slack/).

### slack follow/unfollow

Admit every message of a thread, or stop.

```sh
{{command}} slack follow <message>
{{command}} slack unfollow <message>
```

Follow the Slack thread of a message, named by its ref (&lt;conversation&gt;/&lt;ts&gt;) or permalink, so every message of it is admitted, or stop following it.

Examples:

```sh
{{command}} slack follow https://acme.slack.com/archives/C024BE91L/p1700000000000100
```

See [Connect Slack](/guides/slack/).

## Setup

### install

Write the hooks, MCP and skills into agent homes.

```sh
{{command}} install [--home <dir>]... [--dry-run] [--print-skill <name>]
```

Write into every agent home {{name}} finds, or each `--home`: the MCP registration, the Stop, SessionStart and UserPromptSubmit hooks, the turn_end permission and the bundled skills, also into ~/.agents. settings.json and the MCP registration are backed up before their first change; a skill is replaced only while it is unedited. Run it again after each upgrade.

| Flag | Description |
| --- | --- |
| `--home <dir>` | An agent home to install into, instead of every one found; repeatable |
| `--dry-run` | Print what would change and change nothing |
| `--print-skill <name>` | Print the bundled skill with this name and exit |

Examples:

```sh
{{command}} install
{{command}} install --home ~/agent-home --dry-run
```

See [Install](/getting-started/install/).

### app install

macOS: the app, menu bar and the daemon at login.

```sh
{{command}} app install [--no-menu-bar]
```

Install {{name}}.app, with the menu bar and notifications, and the LaunchAgents that run the daemon and the menu bar at login. `--no-menu-bar` installs only the daemon's, which keeps serve running.

| Flag | Description |
| --- | --- |
| `--no-menu-bar` | Install only the daemon's LaunchAgent |

Examples:

```sh
{{command}} app install
```

See [Install](/getting-started/install/).

### trust

Trust a repository in an agent home.

```sh
{{command}} trust [--home <dir>] [--exact] <folder|workspace>
```

Trust a folder's repository in an agent home, the configured one by default, as accepting the agent's trust dialog would; it covers every worktree of it. {{name}} never trusts a folder unless you run this, or the folder is a repository it just cloned for a project whose trust_clones is on.

| Flag | Description |
| --- | --- |
| `--home <dir>` | The agent home that trusts it |
| `--exact` | Trust the folder alone rather than its repository's main checkout |

Examples:

```sh
{{command}} trust ~/src/api
```

See [Troubleshooting](/guides/troubleshooting/).

### uninstall

Take out what install and app install set up.

```sh
{{command}} uninstall [--purge] [--dry-run] [--yes]
```

Take out the daemon's and the menu bar's LaunchAgents, {{name}}.app, the agent homes' entries, the unchanged bundled skills and the Slack tokens. It keeps the config and the data unless `--purge`, and asks first unless `--yes`.

| Flag | Description |
| --- | --- |
| `--purge` | Also delete the state and config directories: the store and its backups, MCP key, logs, config and review profiles |
| `--dry-run` | Print what would be removed and change nothing |
| `--yes` | Remove without asking |

Examples:

```sh
{{command}} uninstall --dry-run
{{command}} uninstall
```

See [Uninstall](/guides/uninstall/).

### store migrate

Migrate the store to this release's schema.

```sh
{{command}} store migrate [--dry-run] [--yes]
```

Take the store to this release's schema version: copy it into &lt;state&gt;/backups, run each migration in its own transaction and check the result. A release's daemon does this on its own when it starts; run it when a build that is not a release asks for it, or to retry a migration that failed and see each step. It asks first unless `--yes`.

| Flag | Description |
| --- | --- |
| `--dry-run` | Print the migrations, the backup and the space it needs, and change nothing |
| `--yes` | Migrate without asking |

Examples:

```sh
{{command}} store migrate --dry-run
{{command}} store migrate
```

See [Upgrade](/guides/upgrade/).

### store restore

Put a backup of the store back.

```sh
{{command}} store restore [--list] [<backup>] [--yes]
```

Replace the store with a backup from &lt;state&gt;/backups, by default the newest this release reads, keeping the replaced store there as a pre-restore copy. What changed since the backup is lost. A backup older than this release is migrated after. It asks first unless `--yes`.

| Flag | Description |
| --- | --- |
| `--list` | List the backups with their schema versions and dates |
| `--yes` | Restore without asking |

Examples:

```sh
{{command}} store restore --list
{{command}} store restore
```

See [Upgrade](/guides/upgrade/).

### config get

Print a configuration value.

```sh
{{command}} config get <key>
```

Print a configuration value, defaults included. A dot names a nested key.

Examples:

```sh
{{command}} config get agent
{{command}} config get sweep.fast
```

See [Configuration](/reference/configuration/).

### config set

Write a configuration value.

```sh
{{command}} config set <key> <value>
```

Write one key of the config file, keeping its comments and layout. The value is read as TOML (true, 5, ["a", "b"], "quoted") and as a string when it is not TOML. A key no setting reads, a workflows.&lt;name&gt; key whose name is none of the profile's workflows (doctor lists them) nor a disabled plugin's, or a value the configuration would refuse, changes nothing. The previous file is kept beside it as a backup. The daemon applies profile live; any other key after a restart.

Examples:

```sh
{{command}} config set workflows.task-check-on.enabled false
{{command}} config set sweep.fast 5m
{{command}} config set plugins.github.automated_reviewers '["acme-bot"]'
```

See [Configuration](/reference/configuration/).

### config unset

Remove a configuration value.

```sh
{{command}} config unset <key>
```

Remove one key from the config file, so its default applies, keeping the rest as written and the previous file as a backup. A table's name removes the whole table, and a table left with no key or comment loses its header too. It removes a key no setting reads too, so a file that does not load can be fixed one key at a time.

Examples:

```sh
{{command}} config unset sweep.fast
{{command}} config unset workflows.task-check-on
```

See [Configuration](/reference/configuration/).

### version

Print the version.

```sh
{{command}} version
```

Print the version of {{name}}.

Examples:

```sh
{{command}} version
```

## Troubleshooting

### timings

Review, merge and turn durations, waits, tokens.

```sh
{{command}} timings [--since <days>] [--prs] [--turns] [--tags] [--json]
```

What {{name}} recorded: time to review, approve and merge, lead time, who pull requests waited on, turn and brief durations, waits, tokens and a change failure proxy.

| Flag | Description |
| --- | --- |
| `--since <days>` | The days to look back (default 30) |
| `--prs` | Also list each pull request with its milestones |
| `--turns` | Also list each turn with its duration |
| `--tags` | Also list each tag key's values and the dropped spellings |
| `--json` | Print the report as JSON |

Examples:

```sh
{{command}} timings
{{command}} timings --since 7 --prs
```

See [The daemon](/concepts/daemon/).

### intake

Follow, start or cancel an intake.

```sh
{{command}} intake <n>
{{command}} intake without <n>
{{command}} intake cancel <n>
```

Follow an intake until its round starts, start it without waiting for its brief, or cancel it. Ctrl-C stops following, not the intake.

Examples:

```sh
{{command}} intake 42
{{command}} intake without 42
```

See [The brief](/concepts/brief/).

### brief refresh

Make a pull request's brief again.

```sh
{{command}} brief refresh <url>
```

Make a pull request's brief again now. It needs brief.enabled.

Examples:

```sh
{{command}} brief refresh https://github.com/acme/api/pull/7
```

See [The brief](/concepts/brief/).

### brief copy

Copy a review request for a pull request.

```sh
{{command}} brief copy <url>
```

Put a review request with the pull request's title, link and brief on the clipboard, to paste in a chat; where there is no clipboard it prints the request. The profile's actions.toml words it.

Examples:

```sh
{{command}} brief copy https://github.com/acme/api/pull/7
```

See [The brief](/concepts/brief/).

### turn show

A pull request's turns and their records.

```sh
{{command}} turn show <url> [--json] [--color auto|always|never]
```

Print the pull request's turns with their records and answers. Piped or with `--json`, it prints JSON with each one's instructions.

| Flag | Description |
| --- | --- |
| `--json` | Print the book as JSON, as off a terminal |
| `--color auto\|always\|never` | Lay the output out for a terminal; auto styles it on a terminal alone |

Examples:

```sh
{{command}} turn show https://github.com/acme/api/pull/7
```

See [Turns and rounds](/concepts/turns/).

### probe

Prove an agent home end to end.

```sh
{{command}} probe --workspace <workspace-id-or-path> [--home <dir>] [--model <name>]
```

The daemon sends a self-test turn into a new session of the Claude Desktop or Orca workspace and prints its turn as JSON, which proves the agent home, its hooks and its MCP registration work together.

| Flag | Description |
| --- | --- |
| `--workspace <workspace-id-or-path>` | The workspace the probe's session runs in: its Claude Desktop or Orca id or its worktree path |
| `--home <dir>` | The agent home the session runs with (default: the agent's own) |
| `--model <name>` | The agent's model (default: the agent's own) |

Examples:

```sh
{{command}} probe --workspace ws-123
```

See [Troubleshooting](/guides/troubleshooting/).

## For agents and scripts

### instructions

Run a turn by hand from an agent session.

```sh
{{command}} instructions <intent> [<url>] [<intent flags>] [-- <guidance>]
{{command}} instructions <intent> --turn <id>
```

Run a turn of an intent by hand from an agent session: the daemon prepares this worktree, starts the turn on this session and prints its instructions. `--turn` starts the turn {{name}} sent instead and prints its instructions.

| Flag | Description |
| --- | --- |
| `--turn <id>` | Start the turn {{name}} sent with this id |
| `--agent <name>` | The agent that reads them (default: the configured one) |

Examples:

```sh
{{command}} instructions review https://github.com/acme/api/pull/7 -- focus on the API
{{command}} instructions review --turn 66ea4cdcae20
```

See [Turns and rounds](/concepts/turns/).

### turn end/answer

Record how a turn ended; read your answer.

```sh
{{command}} turn end <url> --turn <id> --file <path> [--draft <id>:<rev>]
{{command}} turn answer <url> [--gate <id>]
```

end records how this session's turn ended, from a JSON file, when the session has no {{name}} MCP tool; the file is deleted once stored. answer prints the user's answers to this session's gates that it has not read, or, with `--gate`, every answer that resolved that gate, and marks them read.

| Flag | Description |
| --- | --- |
| `--turn <id>` | The id on the first line of the turn's instructions |
| `--file <path>` | The JSON file that holds the record |
| `--draft <id>:<rev>` | The draft the turn ended on, which sets the record's outcome.draft |

Examples:

```sh
{{command}} turn end https://github.com/acme/api/pull/7 --turn 66ea4cdcae20 --file /tmp/record.json
{{command}} turn answer https://github.com/acme/api/pull/7
```

See [Turns and rounds](/concepts/turns/).

### draft

Write, revise, post, discard or withdraw drafts.

```sh
{{command}} draft new <unit|message> <markdown> [--send [--yes]]
{{command}} draft new <unit|message> --react <emoji> [--send [--yes]]
{{command}} draft edit <id> <markdown> --rev <n>
{{command}} draft discard <id> [--reason <why>]
{{command}} draft retry <id> [--confirm] [--yes]
{{command}} draft write --kind <kind> [--unit <provider>/<key>] [--text <t> | --text-file <path>] [--payload <json> | --payload-file <path>] [--basis <b>] [--hold] [--draft=false]
{{command}} draft read <id>
{{command}} draft update <id> --rev <rev> [--text <t>] [--payload <json>] [--basis <b>] [--draft=false]
{{command}} draft withdraw <id> --rev <rev> [--reason <r>]
```

Your drafts: new writes a reply, or a reaction, on a unit: a Slack message ref (&lt;conversation&gt;/&lt;ts&gt;) or permalink (its thread, or with `--react` the message itself), a pull request URL or owner/repo#n, or &lt;provider&gt;:&lt;key&gt;. It waits in Needs you for your approval; with `--send` it posts once you read it and say yes. edit changes a draft's text at the rev you read, discard drops it, and retry posts a failed one again once you say yes at a terminal. An agent session's drafts, as the MCP draft tools reach them: each is a draft that waits for the user unless a rule of theirs posts it, and `--draft=false` posts it at once from a session the user drives. write drafts on this session's turn's unit unless `--unit` names another; read reaches any draft on that unit or written from it, update and withdraw only those an agent wrote there, never a person's or a workflow's; both apply at the rev read, so a revision made meanwhile is never overwritten. Each prints the draft as JSON.

| Flag | Description |
| --- | --- |
| `--react <emoji>` | new: react instead of replying: to the Slack message named, else to the unit's message |
| `--send` | new: post it now instead of saving it for your approval |
| `--yes` | new `--send`, retry: go ahead without asking |
| `--reason <why>` | discard: why the draft is dropped |
| `--confirm` | retry: post again a draft that may have been posted |
| `--kind <kind>` | A draft kind the unit's plugin declares |
| `--rev <rev>` | The rev you read |
| `--payload <json>` | What the kind's schema shapes beside the text |
| `--basis <b>` | What you read the unit at, such as a pull request's head commit |
| `--hold` | No approval rule of the user's posts this draft; use it for a draft your question pins |
| `--draft=false` | Post at once in the user's name, from a session the user drives; only when the user told you to |

Examples:

```sh
{{command}} draft new https://acme.slack.com/archives/C0123/p1700000000000100 "Friday works"
{{command}} draft discard 12 --reason "answered in person"
{{command}} draft read 42
{{command}} draft update 42 --rev 3 --payload '{"event":"COMMENT"}'
{{command}} draft withdraw 43 --rev 1 --reason other_option
```

See [Turns and rounds](/concepts/turns/).

### hook

The agent hooks install writes.

```sh
{{command}} hook session-start [--agent <name>]
{{command}} hook stop [--agent <name>]
{{command}} hook prompt [--agent <name>]
{{command}} hook mcp-headers
```

The agent's hooks, which install writes into each agent home; they read the payload on standard input and never block by failing. prompt records when you type, which closing a session reads. mcp-headers prints the session's handle and its manager as the headers of {{name}}'s MCP server; the MCP registration runs it.

| Flag | Description |
| --- | --- |
| `--agent <name>` | The agent whose hook this is |

Examples:

```sh
{{command}} hook stop < payload.json
```

See [Turns and rounds](/concepts/turns/).

### serve

Run the daemon.

```sh
{{command}} serve
```

Run the daemon, headless: the store, the sweeps, the cockpit and {{name}}'s MCP server. The daemon's LaunchAgent runs it.

Examples:

```sh
{{command}} serve
```

See [The daemon](/concepts/daemon/).

### app

macOS: the menu bar and notifications.

```sh
{{command}} app
```

Run the menu bar and the notifications, a client of the daemon. {{name}}.app runs it.

Examples:

```sh
{{command}} app
```

See [Cockpit, terminal client and menu bar](/concepts/surfaces/).

This page is generated from `{{command}} help` by `make docs-ref`.
