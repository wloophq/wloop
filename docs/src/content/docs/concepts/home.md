---
title: The home and decision queues
description: The cockpit's home, the decision kinds a task waits on, how the briefing words them, and how a profile or a plugin changes it.
---

What waits on you is one queue, Needs you: every decision of every kind, in the profile's order. The cockpit's home and its Needs you view, the menu bar and its banners all show that queue; the decision kinds below decide each item's primary action, and you never walk them as separate lists. Every place counts it the same: the briefing's counter, the home section's See all, the menu bar's title and section, and `GET /api/queue`'s total are one number, the queue's items, so a task with two open gates counts twice. The cockpit opens on the home: one or two sentences that count what waits on you, the first items of Needs you, the first rows of a few views, and a field to capture what is on your mind. The daemon composes all of it from the profile (`GET /api/home`); the cockpit only draws it.

## Decision kinds

A decision is something a task waits on you for. Its kind is one of a closed list: `answer` (an agent's question or a post), `approve-plan`, `send-draft`, `review-step`, `last-step` (the work waits only for its last step at its source, such as a merge, which you take there), `pick-someone` (such as a reviewer) and `act` (a proposal or a trust request).

`decisions.toml` maps each gate kind to a decision kind; each plugin's layer maps its own situations and link signals in its own `decisions.toml`:

```
profiles/default/decisions.toml      [gates] question = "answer", plan = "approve-plan", ...
plugins/<id>/decisions.toml          [situations] merge = "last-step"   [signals] ready = "last-step"
```

The GitHub plugin maps `no_reviewer`, your own pull request with no reviewer asked, to `pick-someone`. In a repository where nobody reviews, its `reviewer_required` predicate says no reviewer is needed, and such a pull request is `merge`, a `last-step`, once its checks are green:

```toml
# plugins/github/predicates.toml of your profile
reviewer_required = "!(pr.owner in ['acme-solo'])"
```

The fact `task.decisions` lists the kinds a task waits on, the oldest first: those of its open gates, a draft you approved whose delivery failed as a `send-draft` until you retry or discard it, and, while the task is open, those of its units, so a done or dropped task's threads and pull requests wait on nothing while a question still open on it does. `task.decision_since` says since when the oldest waits. Each kind names a view of `views.toml` (`decide-answer`, `decide-last-step`, ...) that lists its tasks, which Needs you walks one kind after another; those views, and the home's own, set `rail = false`, so the rail leaves them out. A view may not be named `home`, the cockpit's home route.

## The briefing

`home.toml` lists the counters in order. A counter counts the tasks of a view with its own noun and clause, or the decisions of a kind, one per decision as its queue lists them; a counter of a view drawn as the queue (`layout = "queue"`) counts the items of the queue of every kind instead. The bundled briefing counts the items of Needs you as things that wait on you ("1 thing waits on you", "2 things wait on you", a task with two open gates counting twice), the tasks the loop handles and those with other people:

```toml
[[counters]]
id     = "needs-you"
view   = "needs-you"
noun   = { one = "thing", other = "things" }
clause = { one = "{counter} waits on you", other = "{counter} wait on you" }

[[counters]]
id     = "loop"
view   = "in-loop"
noun   = { one = "task", other = "tasks" }
clause = { other = "the loop handles {counter}" }
```

Each counter with something to count is a clause, `{counter}` where its count goes; the clauses are joined into sentences of at most `per_sentence`, with `join`, `last_join` and `end`. A count reads as `count` (`{n} {noun}`). When every decision a kind counts is of one plugin's units, the count uses the plugin's noun and clause, from its `ui.toml` (`noun`, `[decisions.<kind>] clause`); when several plugins share it, each plugin's count is listed and the kind's own clause stands. When nothing counts, the briefing says `empty`.

## Sections and capture

Each `[[sections]]` shows the first `limit` rows of a view, titled by the view's label, each with the time its `time` names (`owed` or `moved`); its link opens the whole view. A section of a view drawn as the queue (`layout = "queue"`) shows the first `limit` items of Needs you instead, in the queue's order, each under its kind's word (its `word`, as `GET /api/queue` serves it, so two items of one task read apart), counts them all, and says `decisions.toml`'s `empty_all` when there is none; the home reads the queue once for its counter and its section. The bundled sections are `needs-you` and `home-stalled`, the open tasks no agent is working on, those that have not moved for the longest first.

## Needs you and the decision queues

The view `needs-you` sets `layout = "queue"` and no `when`: such a view lists the tasks of the views `decisions.toml`'s kinds name (the union of their `when`s), and a profile that edits a kind's view moves it too; a `when` of its own replaces that. The rail, the terminal, every counters page, the daily digest and the review's steps count such a view by the items its queue serves, as the menu bar and the floating widget do, so a task with two decisions counts twice. The cockpit draws it as the queue of every kind, one decision at a time, and its route takes a kind (`#view=needs-you&kind=send-draft`) to narrow it to that kind's queue. A view of yours can open that narrowed queue in place of a page of its own: its `opens` names the view and the kind (`opens = { view = "needs-you", kind = "send-draft" }`), which the cockpit follows. A draft an open question pins shows inside that question's item, not under `send-draft`. The review's Drafts to send step lists the tasks that hold a draft to send (`decide-send-draft`).

A counter of a kind opens its queue (`#queue=<kind>`): the kind's decisions one at a time, in the order of the kind's view, each decision standing for its task's `task.decision_since` (the bundled views list the soonest due first, the undated after, then the oldest decision of that kind first), ties in the view's order of their tasks, a task's oldest decision first, one item per decision, so a task with two open questions is two items. An item is a task's open gate, offered with the gate's card under the task's row, which opens the task, or a state of one of its units, offered with the unit's situation, which names its unit (`situation.unit`, the unit as `provider:key`), so two units of one task in the same situation are two items. A gate's card, here and on the task's page, shows what the gate asks, what each intent does (its `summary`) when the gate sets `card_says = true` in `gates.toml`, as Review the diff does, and, for a `step` gate, the units its task holds with their titles, linked to their sources: the `review-step` queue's Review the diff names the pull request to review. A step whose subject is gone leaves the queue on the next sweep, withdrawn by its workflow's `[gates.withdraw]`. Its primary action is, for a gate, the kind's `primary` intent when the gate offers it, else the gate's first; for a draft you approved whose delivery failed, the verb whose handler is `retry` on the draft's own task, at the draft's rev, worded as `tasks.toml` words that verb (`kind = "verb"`, with its `task` and `args`); for a unit, the plugin layer's `[primary]` of the kind, a catalog action of its units or `open`, which opens the unit at its source. No queue merges: a unit that waits only for a merge opens where you merge it. The queue's title is the plugin's `[decisions.<kind>] queue` when every item is that plugin's, else the kind's. `GET /api/queues/<kind>?q=<lens query>` narrows a queue as the counters narrow.

`GET /api/queue` is Needs you, the queue of every kind, titled by `decisions.toml`'s `queue_all`, saying `empty_all` when it holds nothing, and naming the view drawn as the queue. Its items carry their kind, the kind's noun for one item (`word`, a plugin's `ui.toml` noun for its units, as the counters word them), the kind's `tone` (a design token, set by `decisions.toml`'s `[kinds.<kind>] tone`, `me` when unset; the bundled `approve-plan` is `late`) and when the decision began (`since`), and come in the kinds' `order`, a kind the order leaves out after the listed ones, each kind's items as their own queues list them; with `decisions.toml`'s `sort = "newest"` they come instead newest decision first, whatever their kind. It takes the same `q`. A question whose options, or whose yes, pin held drafts is one `answer` item whose choices each carry the draft picking it approves, the recommended one marked, and what its button says (`strings.toml`'s `Post {option}`, filled with the draft's verdict as its plugin words it, else the choice's label); a yes/no question's choices read as its notification's yes and no. While the question's message is open, from before its gate opens until it settles after its answer, those drafts wait on it and count as no `send-draft` of their own, in the queues, the counters and `task.decisions`, since approving one alone is refused. Once the message closes, a draft still held counts again. An item whose card cannot be read, a question whose pinning message cannot be read or a failed delivery whose draft cannot be read, leaves the queue rather than show the question without its drafts or a retry without its revision: the daemon logs it once while the reason stays the same, and every other item, and every count of the queue (the briefing's counters, the home's sections, the rail and each kind's queue), are served without it. A menu bar whose read of the queue fails keeps the last queue it read, and its menu and banners go on. Each `kind` parameter keeps only the items of that decision kind (`?kind=answer&kind=send-draft`), every kind when none, and an unknown kind is refused as the per-kind route refuses it; the answer's `kinds` list every kind in the queue's order, each titled by its `queue` words, which the floating widget's filter chips show.

In the cockpit a queue's route keeps its kind (or its list of tasks) through every link the queue opens, so opening a task from a queue and closing it brings the queue back. The screen draws and runs only the queue its route names: while another one loads it shows the loading line, and a failed load shows why until a load succeeds. Enter runs the item's primary: a gate's intent as its card does, a draft's at the revision on screen (with the edited text while you edit it), a catalog action through the same path as the unit's detail, with its confirm, its input and its basis. `j` and `k` walk the items, as do the Next and Previous buttons beside the progress, `o` opens the unit at its source, Esc goes home. On a draft's card `e` edits, `x` discards, `m` closes without a message and `n` stops the conversation's nudges, each only when the card offers that action; a refused one says why, and a key the card does not offer goes on to its other binding. Each button shows its key. On a gate's card the digits pick its intents, focused or not.

### In the terminal

```sh
{{command}} needs                                   # Needs you in its order
{{command}} needs source:github @ops --kind answer  # narrowed as the cockpit's lens narrows it, to one kind or more
{{command}} needs --kind send-draft --open          # the cockpit on the same queue
{{command}} needs show <ref>                        # one item: what it asks, its options and the commands it takes
{{command}} needs approve <ref>                     # its primary, as the cockpit's button runs it
{{command}} needs answer <ref> <option>             # a question's answer; --text <answer> for your own words
```

`needs` reads `GET /api/queue` and passes its query and its kinds on, so it lists what the cockpit's queue lists for the same `q`, item for item. An item's `<ref>` is its gate's id; a situation of a unit, which no gate decides, is `<kind>@<unit>`, since a unit makes at most one decision of each kind, and its primary runs from its task (`{{command}} open '#task=<id>'`). On a terminal each item shows its ref, its kind's word, its task, its age and its primary, with what it asks under it; piped, it is one tab-separated line per item: ref, kind, task, title, since (RFC 3339), primary and what it asks. The cockpit narrows its queue by one kind at most, so `--open` takes one `--kind`.

`needs approve` and `needs answer` resolve the item's gate through `POST /api/gates/{id}/{intent}`, as the cockpit does. A draft's approval, and an answer whose option posts a draft, show the draft and ask at a terminal unless `--yes`, refuse a stale draft, and send the rev shown, so a revision made meanwhile is refused (see [Approval](/concepts/approval/)); approving a failed delivery posts it again. Your own drafts are `{{command}} draft new`, `edit`, `discard` and `retry`.

## Search

`GET /api/search?q=<lens query>` finds every task the query matches in the rail's views, accents and case aside, and groups them by `omnibox.toml`'s `[[search.groups]]`: a result goes to the first group whose view holds it, else to the last group (`search.other`). A group shows its first `search.limit` results, those whose title or unit holds the query as whole words first, then the view's order, and counts them all; each result lists the rail views it appears in.

## Typed text

`POST /api/omnibox/resolve` classifies what you type and runs nothing:

```
one token a plugin claims (a pasted address)    -> unit: its tasks and the actions its row offers
one token that is one unit's label or short label -> the same
first word one of a verb's words:
  each ref names one unit or task                -> verb: one operation per ref, to confirm
  a ref names more than one                       -> agent (never guessed)
  a ref names nothing                             -> search
  no ref, and the verb has an op                  -> verb: capture or start the rest of the text
anything else                                     -> search
```

`omnibox.toml`'s `[verbs.<id>]` list each verb's `words`, in every language in one list (vocabulary, not a translated text), and its target: a catalog `action` on each unit named, a task `verb` on each task named, and an `op` (`capture` or `start`) for text that names nothing. A verb whose task verb resolves a gate (approve, answer, edit, retry, dismiss), or whose action resolves a gate, posts or discards unpublished work (`draft.edit`, `draft.retry`, `draft.close-silently`, `draft.skip-workflow`, `plan_apply`, `plan_dismiss`, `remove_force`), does not load: a gate is resolved on the gate itself. A verb on an action the bundled vocabulary names that no enabled plugin offers leaves the omnibox quietly, in whichever layer it is declared; any other unknown action is a problem. A lone ref (a pasted address, a unit's key or label, a task id) shows its unit, or the task itself when it holds none.

A ref is read as an address first: a plugin's resolver claims a message's address, and the unit codecs read a unit's page or its key, such as a pull request's URL or its `owner/repo#n`, whether or not the loop holds that unit; a key typed in another case names the unit the loop already knows. Otherwise it is compared, accents and case aside, with the label and the short label (the label after its first `/`, such as `repo#n`) of every unit an open task links or a row lists; a short label two units share goes to the agent as ambiguous, and no label is compared while the rows cannot be read. A unit the loop does not hold yet shows the actions of the row its plugin derives from its source, the ones that row would offer once held (for an open pull request of someone else: review, track, take over), and each runs on that row. A unit whose row cannot be read, or whose source has none, shows no action and says why. An operation on an action whose row asks a question first, such as take over, shows that question in the checklist. After a verb's refs comes the guidance of each action operation: it starts at the first plain word after a ref, unless that word alone joins two refs (`review a#1 and a#2`), and runs to the end, refs, paths and addresses included (`review <pr-url> compare with acme/api#9`, `review <pr-url> read <doc-url>`, where a ref after a lone word that names nothing is guidance too). Words before the first ref are dropped. The operation carries the guidance with the input the action's spec declares, cut at the intent's `max` as it will run, so the checklist shows it to change; an action that takes no free-text guidance carries none, whoever proposed it, and a task verb's operation takes none from typed text. No operation runs, typed or proposed by the omnibox's agent, that no verb targets.

In the omnibox the arrows (or Ctrl+N and Ctrl+P) walk the choices: the operations to confirm, a pasted address's unit, the agent where only it would help, then every search result of every group; the first is selected when results arrive, a selection stays on its choice while the results redraw, and new text starts over. Enter runs the selection, Cmd+Enter asks the agent, Esc closes from anywhere in it, and Tab stays inside it. The floating panel shows an empty omnibox each time it comes back, in the daemon's current strings, and reloads when the daemon serves another build.

`POST /api/omnibox/run` runs the operations you confirmed, in order, each as one request to the handler a click reaches (`POST /api/units/<provider>/<key>/<action>`, `POST /api/tasks/<id>/<verb>`, `POST /api/tasks`), with your request's headers, so each is refused or gated exactly as that click; each result keeps the handler's status, refusal and output. An operation no verb targets is refused alone, and the others run. `start` captures a task briefed with the text, titled as the `start` intent titles a capture, then starts it in the repository named; the start is not tried when the capture fails.

## Changing it

A user profile's `home.toml` replaces the keys it sets, and a list of counters or sections the whole list; `decisions.toml` and a plugin's `plugins/<id>/decisions.toml` replace the mappings they name. The words are localized like every profile text: `locales/<tag>/home.toml` and `locales/<tag>/decisions.toml` translate them, a plural text form by form.
