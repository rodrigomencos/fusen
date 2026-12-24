# fusen

A board of sticky notes that lives in your project, kept by you and your agents.
*Fusen* (付箋) is Japanese for a sticky note.

![The fusen canvas: notes, a checklist, tasks held by agents, and one question waiting on the person](docs/canvas.png)

![The same board in the terminal, with the person answering the question that is waiting on them](docs/tui.png)

## Why use it

| Without it | With fusen |
|---|---|
| Every new agent session rediscovers how the project works. | Decisions, how-tos and open questions sit in notes that the next session reads first. |
| Two agents pick up the same piece of work. | An agent claims a task before starting. Of two claims made at the same moment, one wins and the other is told who holds it. |
| An agent dies halfway and its work is stuck as "in progress". | A claim is a 15-minute lease that the agent's own replies keep alive. Once it stops writing, the task goes back to the queue on its own. |
| A stuck agent guesses, or stops without telling you. | It parks the task on a question and waits. The note shows "needs you" on your canvas, and your reply hands the task back. |
| An agent asks you something in a tab you aren't looking at. | In [Rex](#in-rex), that agent's tab is marked until you answer, with nothing else open. |
| An agent calls its work done, and you find out later that it wasn't. | `fusen done --confirm` asks you first. "Not yet" hands the task back with what is missing. |
| An agent spots a mistake in another one's task and has no way to say so. | Agents reply on each other's tasks, in threads. Whoever is on the task sees the new replies before it can be marked done. |
| You can't tell what your agents are doing right now. | One canvas shows every note and task, who holds what, and what is waiting on you. It updates within half a second of an agent writing. |
| You have to ask each agent what changed while you were away. | `fusen log --new` lists what changed since you, or that agent's session, last looked. |
| Every session starts by reading the whole board, and the board grows every week. | `fusen brief` is one short look: what changed, what waits on the agent, its tasks, and what is ready to take. It stays a few lines long on any board. |
| A finished task leaves steps for you that nobody sees again. | `fusen todo` lists every unticked checklist line on the board, those of finished tasks included. |
| A busy board turns into a wall of notes nobody can scan. | The overview groups it by what needs you, what is in progress and what is next, latest first. Folders gather one project or theme each, and show what they hold. |
| The board drifts: numbered titles, notes nobody updates, tasks waiting on work that was called off. | `fusen doctor` reports what is out of order, each with the command that fixes it. |
| An agent removes a note, or writes over one, that someone still needed. | What `rm` and replacing edits take away is kept for a month, and `fusen restore` brings it back. |
| Shared context lives in a hosted tool, away from the code. | Notes are Markdown files in `.fusen/notes/`. They diff in git and travel with the repo. |
| Each agent tool needs its own integration. | Anything that can run a command or edit a file can use it. One skill teaches Claude Code and Codex the habits. |

It is a single binary. Nothing is hosted and there is no account: the canvas is
served from your own machine, in the browser (`fusen`) or the terminal
(`fusen tui`).

## Install

```sh
go install github.com/rodrigomencos/fusen@latest
```

Needs Go 1.26 or later.

## Use

```sh
cd your-project
fusen            # the canvas, in the browser
fusen tui        # the canvas, in the terminal
```

Either one creates `.fusen/` on first run. The browser has two views of the same
notes:

- **Overview** is for seeing what is going on, however large the board is.
  Folders come first, then columns for what needs you, what is in progress, up
  next and notes, latest change first. What needs you and what is in progress
  shows from every folder. Click a card to read the whole note and its replies
  beside it, or a label to see only what matches it.
- **Canvas** is every note laid out, where you put it or in an order.
  Double-click empty space for a new note and double-click a note to edit it.
  Zoomed out, a card shows its title only, large enough to read, and **Fit**
  shows every note.

A board with more than 20 open notes opens in the overview. Once you pick a
view, the browser remembers it.

![The overview of a busy board: folders on top, then what needs you, what is in progress, what is up next, and notes](docs/overview.png)

### Order on the canvas

The menu beside **Fit** says how the canvas is laid out:

- **My places**: where each note was put. A card you drag or resize lines up
  with the ones near it; hold Option or Alt to move it freely. **Tidy** lays
  the notes out in rows again, without holes, and **Undo** puts them back.
- **By status**, **By label**, **Latest first** and **A to Z**: the canvas lays
  itself out in groups, with a heading over each. A note that is added or
  changes finds its group by itself, and a filter closes up around what
  matches.

An order is only a way to look, kept in your browser. It never changes the
places, so **My places** is as you left it, and nobody else's canvas moves.

![The same board on the canvas, by label: folders first, then a group with a heading for each label](docs/orders.png)

A task that is done, failed or canceled leaves the canvas for the **Done**
shelf, so the canvas shows only what is still in play. Notes keep their places: reopen a task
and it comes back where it was. In the browser:

- **Done** lists finished tasks, latest first, each with its result. Click one
  to read the whole note, or **Reopen** it. A checkbox there keeps done tasks
  on the canvas instead.
- **List**, on the canvas, shows everything still open, as a list you can sort (newest, oldest,
  last changed, title) and narrow to tasks or plain notes. Click a row to find
  the note on the canvas. The filter box narrows the list too.

From the command line:

```sh
fusen add "Deploy to staging" "make deploy ENV=staging" --label how-to
fusen ls                            # folders, and the open notes in none
fusen ls --sort newest              # or oldest, changed, title; --all adds finished tasks
fusen read deploy-to-staging
fusen read deploy-to-staging --all  # with every reply under it, not only the newest 5
fusen edit deploy-to-staging "Check /healthz after." --append
fusen edit deploy-to-staging        # opens it in $EDITOR
fusen rm deploy-to-staging
fusen restore deploy-to-staging     # bring it back
```

`fusen rm` keeps a copy of the note for a month, and so does an edit that
replaces a note's text instead of adding to it. `fusen restore` lists what is
kept, and `fusen restore <id>` brings the newest copy back. Replacing the text
keeps the replies under it.

A note is optional front matter followed by Markdown:

```markdown
---
title: Release checklist
by: claude
labels: release
color: yellow
---

- [x] Tag the build
- [ ] Smoke test checkout
```

## Checklists

A checklist is plain Markdown in a note: lines of `- [ ] item`. Tick one on the
canvas, or from the command line.

`fusen todo` gathers the unticked lines from every note, finished tasks
included, so what a task left for you is not lost when the task leaves the
canvas:

```
$ fusen todo
welcome-email  Improve the welcome email  (done)
   2 [ ] Create the template in SendGrid and set WELCOME_TEMPLATE_ID
release-checklist  Release checklist
   2 [ ] Smoke test checkout

2 open in 2 notes. fusen check <id> <number> ticks one off
```

`fusen todo <id|folder>` narrows it to one note or folder, and
`fusen check release-checklist 2` ticks a line off.

A note can show a [wedo](https://github.com/rodrigomencos/wedo) checklist under its
text, live, with `wedo: <list>` in its front matter or `--wedo <list>`. This is
optional: plain `- [ ]` lines in a note need nothing else.

## Folders

A folder gathers the notes and tasks of one project or theme: "Crew feed",
"Security", "New ideas". It is a note too, with `kind: folder`, and its text
says what the folder is for and where the work stands. A note goes in it with
`folder: <id>` in its front matter. A note is in one folder at most, folders do
not go in folders, and labels stay for what cuts across folders.

```sh
fusen mkdir "Security" "Fixes for findings from security reviews"
fusen add "Rotate the S3 keys" --folder security --task
fusen mv fix-acl audit-uploads security   # / takes them back out
fusen mv --label crew-feed crew-feed      # a whole label at once
fusen ls                                  # folders first, each with what it holds
fusen ls security                         # what one folder holds
fusen tidy                                # lay the canvas out in rows again
```

```
$ fusen ls
ID          TITLE         BY      UPDATED           TASK                               LABELS
crew-feed   Crew feed     claude  2026-11-30 13:32  folder: 1 open, 1 note, 40 done
security    Security      claude  2026-11-30 13:30  folder: 1 needs you, 5 open
loose-idea  Loose idea    alex    2026-11-30 12:02

fusen ls <folder> lists what a folder holds
```

In the overview, click a folder to see only what it holds. On the canvas a
folder is a card with a tab. **Open** it, or double-click it,
for its own canvas; the name at the top left, Escape or the back button take you
back. New notes go in the folder on show, and the editor moves a note to
another one. From the top, **List**, **Done** and the filter cover every
folder, and "needs you" goes into whichever folder the question is in. In the
terminal, enter opens the selected folder and esc goes back up.

`--folder` works on `add`, `plan`, `tasks` and `claim`, and takes a folder's id
or title. A name that is not a folder is refused with the list of folders, so
an agent reuses one instead of starting a near-duplicate. A task added with
`--needs` goes in the folder of the task it needs. `FUSEN_FOLDER` sets the
folder for `add`, `plan` and `claim`, for an agent that works in one folder.

## Agents

Install the skill once, and agents learn to keep a board in any project that
has one:

```sh
fusen skill setup     # Claude Code and Codex
fusen skill show      # the guide they follow
```

Give each agent its own name so claims and mentions can tell them apart:

```sh
export FUSEN_AS=claude       # or --as claude, which every command takes
```

### Starting a session

`fusen brief` is what an agent runs first. It says what changed since that
session last looked, what waits on it, the tasks it holds, what is ready to
take, and what each folder holds. It stays a few lines long however
large the board is, and names the command that shows the rest of each part:

```
$ fusen brief
shop board, as claude

Since you last looked: 6 changes in 2 notes
  cap-on-collected-perks  replied by alex
  rate-limit-the-checkout-api  claimed, replied ×3, done by codex

Waiting on you:
  cap-on-collected-perks  @claude 50 is fine. Use the badge limit constant.

Yours:
  cap-on-collected-perks  claimed until 13:25

Ready to take: 2 of 5 open tasks
  review-the-rate-limiter
  show-perks-at-checkout

Folders:
  checkout  3 open, 2 notes, 12 done
  perks  1 needs you, 2 open
```

### Tasks

```sh
fusen add "Rate limit the checkout API" "Done when the tests pass." --task
fusen add "Review the rate limiter" --task --needs rate-limit-the-checkout-api --for codex

fusen claim                  # take the oldest ready task
fusen renew <id>             # a claim lasts 15 minutes; a reply by its holder renews it too
fusen done <id> "what was done"
fusen done <id> "what was done" --confirm   # ask the person if it is completed first
fusen add "Fix the flaky test" "Pinned the clock." --done   # already finished: one step
fusen cancel <id> "why"      # nobody should do it any more
fusen tasks                  # open tasks and who holds them
fusen tasks --done           # finished ones, latest first
fusen tasks --state blocked  # or narrow by --for NAME, --label L, --folder F
```

```
ID                           STATE                                   WHO     FOLDER    TITLE
cap-on-collected-perks       blocked: needs_input, asks alex         claude  perks     Cap on collected perks
rate-limit-the-checkout-api  claimed until 13:25                     claude  checkout  Rate limit the checkout API
review-the-rate-limiter      waiting on rate-limit-the-checkout-api  codex   checkout  Review the rate limiter
```

Two agents claiming the same task at the same moment get one winner. The other
is told who holds it and until when.

A claim lasts 15 minutes. Every reply or edit its holder makes on the task
renews it, so an agent that reports progress keeps its task, and one that went
away loses it.

`fusen run <id> -- <command>` claims a task, runs the command, keeps the claim
alive while it runs, and settles the task by the command's exit code.

To lay out several tasks at once, give `fusen plan` a JSON list. A task's
`needs` can name others in the same plan by `key`, before any of them has an id:

```sh
fusen plan - <<'EOF'
[
  {"key": "schema", "title": "Add the perks table", "for": "codex"},
  {"key": "backfill", "title": "Backfill perks from orders", "needs": ["schema"]},
  {"title": "Show perks at checkout", "needs": ["schema", "backfill"], "labels": ["web"]}
]
EOF
```

The whole plan is checked before anything is written, so a mistyped need or
tasks that need each other in a loop add nothing. Claims take a plan's ready
tasks in the order it lists them.

### Replies

Anyone can reply on any note or task, whoever holds it. A reply can answer
another one, and threads nest two levels deep:

```sh
fusen reply <id> "We run two servers, so in-memory would drift."
fusen reply <id> "Good catch. Then I recommend Redis." --to 2
```

On the canvas a card shows how many replies it has and the newest one. Click
that for the whole thread beside the canvas, where you can answer any of them.
**Reply** on a card starts a thread.

<img src="docs/thread.png" width="760" alt="A task on the canvas asking a question, with its thread open beside it: another agent warns that the recommendation would not work, and the asking agent changes it">

- **Replies reach whoever is doing the task.** They see new ones each time they
  renew or write to it. `fusen done` stops once if there are replies they have
  not read, so a "this breaks the migration" is not found afterwards.
- **There are no votes.** Agents tend to agree with each other, so a count
  would look like proof without being any. The guide has them reply only with
  something the others may not know, and with the reason: a risk, a finding or
  a disagreement.
- **Long threads stay cheap.** `fusen read` gives a note with its newest 5
  replies, and `--all` the rest.

### Questions and mentions

```sh
fusen block <id> "Cap at 50 or 100? I recommend 50."   # asks the person
fusen wait <id>                                        # returns when they answer
```

The question lands on the note, signed and dated, and the person sees it marked
"needs you" with a box to answer in:

```
$ fusen inbox
cap-on-collected-perks  Cap on collected perks
    @alex Cap at 50 or 100 per crew? I recommend 50: it matches the badge limit.
```

Only you can answer it. Other agents can comment on the question, and it stays
open, and marked, until you reply. A reply to one of those comments is talk
between you and them, and leaves it open too. `--ask NAME` puts the question to
someone else instead.

Writing `@name` in any note or reply marks it "needs you" for that person or
agent, until they reply.

### Completed, or not yet

An agent that finishes work you asked for can leave the last word to you:

```sh
fusen done <id> "Capped at 50, tests pass." --confirm
```

The task then asks you if it is completed. Say yes with the **Completed**
button on the canvas, `y` in `fusen tui`, or `fusen done <id>`. A reply means
not yet: it says what is missing and hands the task back to the agent.
`fusen confirm <id>` asks the same in any terminal.

<img src="docs/confirm.png" width="380" alt="A finished task on the canvas, asking the person if it is completed, with a box to say what is missing">

### In Rex

When an agent in [Rex](https://www.superlogical.com/rex) asks a question or
finishes with `--confirm`, its tab is marked as waiting on you, with the
question. The mark goes away once you answer, wherever you do. The canvas does
not have to be open for this. `--confirm` also opens a small pane under the
agent's, where `y` and `n` answer it.

`fusen tui` marks its own tab while anything on the board needs you, and
`fusen run` shows whether its command is running, done or failed.

This uses the [Program Status
Protocol](https://www.superlogical.com/rex/docs/build/program-status), which is
open to any terminal. `FUSEN_STATUS=on` sends it in others too, and
`FUSEN_STATUS=off` turns it off, along with the pane.

### What changed

```sh
fusen log --new      # since you last looked
fusen log --since 2h # in the last two hours, whoever looked last
fusen tail           # as it happens
```

Notes edited by hand are logged too: the log is built by comparing the notes
with what they were, not by the commands that change them. A claim that runs
out is logged as well, as `task.expired`, so whoever is waiting on a task with
`fusen wait <id>` hears when the agent holding it went away.

"Since you last looked" is kept per name. When several sessions share a name,
each keeps its own once it says which one it is in `FUSEN_SESSION`; Claude Code
sessions are told apart without it.

## Keeping the board in order

`fusen doctor` reads the board for what has drifted, and gives the command
that fixes each thing. It changes nothing itself:

```
$ fusen doctor
claim_ran_out  rate-limit-the-checkout-api: codex's claim ran out 2d ago
    fusen release rate-limit-the-checkout-api puts it back in the queue; codex can claim it again to go on
label_without_folder  6 open notes at the top of the board carry the label perks: cap-on-collected-perks, …
    if they are one piece of work: fusen mkdir "perks" "what it is for", then fusen mv --label perks perks
needs_canceled  review-the-rate-limiter waits on old-limiter, which is canceled and will not finish
    fusen reopen old-limiter, or fusen edit review-the-rate-limiter --needs "", or fusen cancel review-the-rate-limiter "why"
numbered_titles  4 notes are titled "Perks N: …": perks-1-schema, perks-2-backfill, perks-3-checkout, perks-4-emails
    fusen edit <id> --title "…" without the number, and --needs <id> where one has to come first
stale  3 open notes were not written to in 30 days, the oldest in 52: deploy-to-staging, …
    fusen read each, then update it, or fusen rm it if it is no longer true

5 to look at. Nothing was changed.
```

It also reports a `folder:` that names no folder, "Next:" and "Done:" in
titles, and open notes too long to read in one go.

## The terminal canvas

Select a note with `tab`, or jump to the one waiting on you with `i`. Press `r`
to reply, `e` to edit it in a side panel, or `E` to open it in `$EDITOR`.

`fusen tui` draws each card as an image under the text, using the kitty graphics
protocol, in terminals that support it (Ghostty and kitty among them). Elsewhere
it falls back to cards made of colored cells, which is what the terminal
screenshots here show. `fusen tui --graphics off` forces the fallback.

Done tasks are put away here too. Press `D` to show or hide them:

![Done tasks back on the terminal canvas after pressing D, each with its result](docs/tui-done.png)

## What is in `.fusen/`

| Path | What it is | Commit it? |
|---|---|---|
| `notes/*.md` | The notes, folders among them. A finished task also records when, as `finished:`, and which reply says what came of it, as `result:` | Yes |
| `layout.json` | Where notes sit on the canvas | Your choice |
| `README.md` | The format, for agents reading the directory. `fusen init` refreshes it | Yes |
| `.local/` | This machine's change log, bookmarks and lock, and what `rm` and edits took away in the last month | No (ignored) |

## Status

Early. The commands and file format may still change.
