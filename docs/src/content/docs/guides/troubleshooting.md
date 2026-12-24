---
title: Troubleshooting
description: Find out why something did not happen, with doctor, the plan and the logs.
---

## Start with doctor

```sh
{{command}} doctor
```

`doctor` changes nothing. It checks `gh`, each workspace manager (available and reachable; one unreachable manager is an `[info]`, all of them a `[missing]`), a `launch <intent>` check for each intent no enabled manager can launch, the configuration, every agent home (the MCP registration, the hooks, the permission, the skills, and Orca's competing status hook), the review profile, the LaunchAgents, the store, the daemon and whether it runs the same version as the CLI, each of its jobs (a failure, a success overdue, a run past its timeout), the start-up reconcile, whether workflows are paused, each plugin (a binary missing or not trusted, one down, one that cannot finish its report, with the error and since when), each workflow, the `PATH` the login shell gives the daemon, and git access without prompts. Each problem comes with its fix on its own line. Piped, it prints one `[ok]`, `[info]` or `[missing]` line per check.

| Variant | Shows |
|---|---|
| `doctor --git` | runs an `ls-remote` now, as the daemon would, to check git access |
| `doctor --load` | what the daemon spent since it started: calls, spawns and rate limit points |
| `profile show <owner/repo>` | which profile blocks a round there reads |
| `probe --workspace <id-or-path>` | sends a self-test turn into a new session of the workspace, to prove an agent home end to end |

## Why did nothing happen to this pull request?

```sh
{{command}} plan --unit https://github.com/acme/api/pull/7
```

It lists the unit's plan items, then every workflow that gives it none, with the facts its condition read and the reason beside them, such as `pr.review.reason = nothing new since my last review`. Common reasons:

- the pull request is from a fork, a draft, or by an author who is not a member, collaborator or owner (see `plugins.github.trusted_authors`);
- its owner is not in `plugins.github.owners`;
- the agent of its workspace is working, or you have the workspace focused in its manager;
- no enabled manager can launch the round's session: `doctor` names the intent in a `launch <intent>` check, and the round's failure lists each manager's reason (Claude Desktop, say, cannot start a session without the checkout's project settings, so such a session needs Orca in `workspace_managers`);
- the per-pull-request daily cap (`turns.per_unit_per_day`) held the round (`held (cap)` in the cockpit; `{{command}} review <url>` or `{{command}} address <url>` runs it by hand, outside the cap);
- the pull request, its repository or everything is paused, or the pull request is muted;
- the workspace was deleted by hand (see "Without a workspace" in [The sweep and workflows](/concepts/workflows/)).

## The daemon is not running

Every command that needs it fails within a second and names the fix:

```sh
launchctl kickstart gui/$(id -u)/io.github.{{org}}.{{name}}   # macOS, after app install
{{command}} serve                                               # or in a terminal
```

The menu bar shows `{{app}} ?` until the daemon answers. When the store is the reason, `doctor` says so under the daemon error. If the LaunchAgent is missing or runs another command, `{{command}} app install` rewrites it.

## A job is stuck

The cockpit warns `sweep: running 9h0m0s, past its 15m0s timeout; goroutine dump in ...`, and `doctor` reports `job sweep: running for 9h, past its 15m timeout`. The run ignored its timeout and holds the job: nothing reruns it, and while the stuck run is the sweep acting on its plan, the cockpit's actions that take the loop lock wait behind it. The daemon reports a run five minutes past its timeout, when it writes the goroutine dump that the warning, `serve.err.log` and `doctor` name: keep it for the bug report, then restart the daemon.

For a stuck daemon in general, or one that wrote no dump, take one by hand before restarting. Go prints every goroutine's stack to `serve.err.log` on `SIGQUIT` and exits, and the LaunchAgent starts it again:

```sh
launchctl print gui/$(id -u)/io.github.{{org}}.{{name}} | grep 'pid ='   # the daemon's pid
kill -QUIT <pid>                                                          # the stacks go to serve.err.log
```

`launchctl kickstart -k gui/$(id -u)/io.github.{{org}}.{{name}}` restarts it without a dump.

Under `{{command}} serve` in a terminal, the stacks print there and the daemon does not restart.

## The store needs attention

The menu bar shows `PR !` and the daemon serves only its health when it cannot open the store. `doctor`, the cockpit and the menu bar say why and name the command:

| State | Why | Fix |
|---|---|---|
| migration failed | a migration failed; the store stays at the version it reached and a backup holds the one before | `{{command}} store migrate` retries with each step shown; a store that fails SQLite's integrity check names `{{command}} store restore` |
| needs a migration | a build that is not a release found an older store | `{{command}} store migrate` |
| written by a newer release | the store is at a schema version this release does not read | `brew upgrade {{name}}`, or `{{command}} store restore` |
| a store command is running | `store migrate` or `store restore` holds the store | wait for it to finish |

The daemon checks again every five seconds, so it starts once the store fits; no restart is needed. See [Upgrade](/guides/upgrade/) for the backups and the way back.

## A round is blocked on an untrusted folder

Claude Code asks to trust a folder before it works there. {{name}} never trusts a folder for you. A round that stops on the trust dialog, whether a sweep planned it or you asked for it (Review, Address, Act, Nudge), ends the same way: a session it started is closed, a workspace it created is removed, and its row shows the round blocked with **Trust folder and run** and **Dismiss block**. A request of yours that hit the dialog ends failed, its reason saying the round waits on its start block.

Trust folder and run trusts the folder in the agent homes the block names and runs the round now, in the agent home the blocked session ran with: the one you asked for, of the same intent and with the guidance you gave it, unless you give it new guidance, else the round the sweep planned. It runs only a pull request's round; for another unit, trust the folder with the command below and ask again. A session that ran in its terminal's own agent home (no `agent_home` set) names the home the trust command uses by default and each profile home of an enabled workspace manager that exists, such as Orca's, so the folder is trusted in every home the next session may start in.

You can also trust it yourself; the round goes ahead on the next sweep:

```sh
{{command}} trust ~/projects/api
```

It trusts the main repository root, which covers every worktree of it; `--exact` trusts the folder alone. A start that stops on another question of the agent, such as which MCP servers of the project to enable, is blocked the same way, offers only Dismiss block, and lifts once you answer the question in a session there; a round the sweep planned in a workspace that already exists is skipped instead, and planned again on its next trigger.

## A turn ended without a record

The card shows `needs-me` with `stopped: ...`. Common causes: the session ran outside the enabled workspace managers (a record needs the process handle that `ORCA_TERMINAL_HANDLE` carries in an Orca terminal, `ORCA_AGENT_SESSION_ID` in an Orca chat, or `CLAUDE_CODE_HOST_SESSION_ID` in a Claude Desktop session), the home lacks the MCP registration, its `headersHelper` or the `X-Loop-Key` header (`{{command}} install` fixes it; `{{command}} doctor` names which), or the daemon was down when the agent recorded. Continue sends a resume turn.

To prove a home end to end:

```sh
{{command}} probe --workspace <workspace-id-or-path> [--home <dir>]
```

It sends a self-test turn into a new session of that workspace: the Stop hook's block, two questions for you to answer through `turn_end`, and a resume in a new session. Its pull request is synthetic, so nothing reaches GitHub.

## Claude Desktop comes to the front

{{name}} imports each new Claude Desktop session with `open -g`, which should leave the app in the background, but the import has been seen to bring Claude Desktop to the front. A round that starts or wakes a Desktop session may do that. List `orca` first in `workspace_managers` to send new worktrees to Orca instead.

## Notifications do not show

Allow them in System Settings > Notifications > {{app}}. If the menu bar is not running, `{{command}} app install` reinstalls its LaunchAgent. Rounds still run at their deadline without notifications; the cockpit shows a warning.

## Logs

The state directory is `~/.local/state/{{name}}/` (or `$XDG_STATE_HOME/{{name}}/`):

| File | Holds |
|---|---|
| `serve.out.log`, `serve.err.log` | the daemon's output under its LaunchAgent; a `held:` line means a cap stopped a round |
| `goroutines-<job>-<time>.txt` | the goroutine dump of a job run stuck past its timeout, the last five of each job |
| `app.out.log`, `app.err.log` | the menu bar's output |

On Linux the daemon's output goes wherever your init system sends it (`journalctl --user -u {{name}}` for the systemd example).

## Inspect a pull request's turns

```sh
{{command}} turn show https://github.com/acme/api/pull/7
{{command}} config get turns.per_unit_per_day
```

`turn show` prints every turn with its records and answers. `config get` prints the effective value of a key, defaults included.
