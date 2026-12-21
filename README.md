# ✧ SERAPH

Terminal orchestrator for coding agents, in an *angel heaven × neofuture* style.
Run Claude Code, Cursor and Codex workers in parallel, each in its own git worktree,
and watch them on one board.

## Supported agents

| agent  | binary         | how it runs                                         |
|--------|----------------|-----------------------------------------------------|
| claude | `claude`       | `claude -p --output-format stream-json --verbose`  |
| cursor | `cursor-agent` | `cursor-agent -p --output-format stream-json`       |
| codex  | `codex`        | `codex exec --json`                                 |

The CLIs you use must be installed and signed in. Check with `seraph doctor`.

## Build

```sh
go mod tidy
go build -o ~/.local/bin/seraph ./cmd/seraph
```

## Use

```sh
seraph                       # board (TUI)
seraph -a cursor --yolo      # default agent cursor, agents may run any command
seraph -a cursor -m grok-4.7-high     # pick a model for this run
seraph models [filter]       # every model per agent, its provider and usage limits
seraph run "add a /health endpoint"   # one headless worker, streamed
seraph ls                    # list sessions
seraph rm <id>               # remove worktree + record (branch kept)
```

### Command view

The home screen is **Command**. On the left are the **conductors**, meaning orchestrators
and missions, with whatever needs you first (a permission request, a mission gate, a
failure), then what is working, then the rest. Below them are **solo workers**. On the right
is the selected conductor: its live team tree (who works, who is merged), where its work
lands, its cost and its last answer. `i` replies to it without leaving the screen, `⏎`
opens it, `T` shows the full tree. `b` switches to the classic board with lanes (in flight
/ needs you / ascended); the choice is remembered.

### Board keys

| key | action |
|-----|--------|
| `n` | summon a worker (`tab` picks the model, `ctrl+y` mode, `alt+⏎` newline) |
| `p` | divine a plan: the planner agent splits a goal into parallel tasks |
| `⏎` | open a session: live transcript, send follow-ups |
| `r` | resume a stopped/failed worker |
| `x` / `d` | stop / release a worker |
| `a` / `y` | model picker / approval mode (safe → confirm → yolo) |
| `g` | projects: switch, create, edit, open notes in Obsidian |
| `t` | the project todo board |
| `N` | new orchestrator: a lead agent that delegates to its own team |
| `T` / `ctrl+l` | the orchestrator's team tree |
| `M` | missions: a team of agents per goal |
| `w` | release the selected worker: validate, merge, push |
| `b` | switch between the Command view and the board |
| `i` | reply to the selected conductor or worker (Command view) |
| `m` | menu: keycap tiles for every action |
| `s` | back to the start screen |
| `c` | MCP servers: browse, install, test, configure |
| `o` | notes: browse and read the project markdown |
| `v` | diff of the selected worker; `?` asks the agent about a hunk |
| `←→ ↑↓` | move between lanes and cards |

Mouse works everywhere: click cards (click again or double-click to open), lane headers, key chips and menu tiles; the wheel scrolls.

Lanes: **⟡ in flight** (working), **☩ needs you** (failed or stopped), **✦ ascended** (done).

## Models and limits

`a` (or `tab` while composing) opens the model picker. Claude Code models are listed
first, then everything `cursor-agent --list-models` offers for your account, then Codex
models from `~/.codex/models_cache.json`, each with the company that makes it (Anthropic,
OpenAI, Google, xAI, Meta, DeepSeek, Moonshot AI, Z.ai, Cursor). Type to filter by name,
id or provider. The choice is remembered and picking a model also picks its agent.
In an open conversation `ctrl+a` switches that worker's model; a different agent starts
a new conversation with a handoff packet. Todos can pin their own model.

Usage bars show remaining Claude, Cursor and Codex limits: 5 hour and 7 day windows
for Claude and Codex, and Auto / API usage for Cursor. They are coloured mint, gold
above 60% and rose above 85%, with time to reset. They show on the board header, the
start screen and the picker. Seraph reads the signed-in CLI credentials and refreshes
the figures on start, every few minutes, and when a Claude worker reports a
`rate_limit_event`. `seraph models` prints the same live snapshot.

## Permission modes and the agent window

`y` on the board cycles the mode for new workers (also `-yolo` / `-confirm` on the command line):

| mode | what runs without asking |
|------|--------------------------|
| `safe` | file edits; anything that needs permission is refused |
| `confirm` | file edits and test/build commands; **every other command waits for you** (Claude Code) |
| `yolo` | everything, inside the worker's worktree |

In `confirm` mode a request such as `git push origin main` pops up on any screen:
`y` allow once, `a` always allow that command prefix for this worker, `n` deny (the
agent is told not to work around it), `⏎` open the worker, `esc` later. Compound commands
(`&&`, `|`, `;`, redirects) always ask. It uses Claude Code's `--permission-prompt-tool`
with a small MCP server (`seraph permit`); `cursor-agent` has no such hook, so there
`confirm` behaves like `safe`.

In a worker's window a bar bounces above the input while the agent works. `tab`
switches between the full transcript and the conversation only: your messages and the
agent's final answers, with thinking, tool calls and progress notes folded into one
"∴ N steps hidden" line (errors always show). The choice is remembered. `ctrl+t`
releases the mouse so you can select text with your terminal (Shift+drag also works in
Windows Terminal), and `ctrl+o` copies the agent's last answer to the clipboard.

## Releasing: validator, merge, push

Workers and missions commit on their own branch (`seraph/<id>`) in a worktree under
`~/.seraph`, so your checkout stays untouched until you release. `w` on a card (or on an
accepted mission) opens the release:

1. **Validate** (`⏎`): an independent validator agent with fresh eyes checks every ask in
   your request, runs the build, tests and linters, and reads the diff for unrelated
   changes, leftovers and secrets. It can read and run checks but cannot edit. It ends
   with PASS or FAIL. On FAIL, `f` sends its findings back to the worker.
2. **Merge** (`m`): only after a PASS on an unchanged branch, into the base branch of your
   checkout, which must be on that branch with no uncommitted changes.
3. **Push** (`P` twice): pushes the base branch to `origin`.

Cards show where each worker stands: `✓ validated`, `✗ validation failed`, `⇢ merged`,
`↑ pushed`. `R` on the missions screen sets the validator's model too.

## Orchestrator: a lead with its own team

`N` starts an **orchestrator**, a Claude agent you talk to that builds and runs its own team:

- it creates subagents (`spawn_agent`), each in its own worktree branched from the
  orchestrator's branch, read-only for research and review, with disjoint paths for
  parallel writers; subagents may have helpers of their own (two levels in total)
- it waits for them, reads their reports, merges their branches into its own and verifies
  the result; if it goes idle while they work, Seraph wakes it with their reports
- every agent sees the team tree and a shared notebook, `TEAM.md` in the project notes,
  where the plan, decisions, spawns and merges are recorded; agents can message each other
- for a big, well-defined feature it can start a mission (with your gates) and merge it later

The orchestrator works **directly in your checkout** on the branch you have checked out
(for example `develop`), so its work and its team's merges land there: Seraph commits its
changes after each turn, but only if your checkout was clean when the turn started, and only
one agent works in a checkout at a time. Subagents still get their own worktrees. It pushes
only when you ask. In the new-task form, `ctrl+o` switches between a worker and an
orchestrator.

`T` on its card or `ctrl+l` in any team member's window shows the live tree: who works,
on what model, and whether their work is merged. The orchestrator runs on Claude Code; Cursor subagents get the team context
in their prompt but not the team tools. The board (TUI) must be open while the team works.

## Missions: a team in a tree

`M` opens missions. A mission is a goal worked on by a team, with Seraph as the
orchestrator:

```
✧ Orchestrator (Seraph)
├─ ♔ Product Owner   spec.md: goal, user stories, acceptance criteria, out of scope   ⏸ you approve
├─ ◎ Analysts ×0-4   answer the PO's questions about the existing code (in parallel)
├─ ♖ Tech Lead       plan.md: 1-5 tasks, each owning a disjoint set of paths          ⏸ you approve
├─ ⌘ Developers      one git worktree each, branched from the mission branch
│  └─ ◉ Reviewer     fresh context: task + spec + diff, up to 2 rounds, then merge
├─ ⚗ Tester          writes and runs tests against the criteria; failures go to a fixer
└─ ♔ Acceptance      the PO checks every criterion against the full diff              ⏸ you approve
```

- Only developers and the tester write. Everyone else is read-only. Developers own
  disjoint paths and are merged one by one into `seraph/m-<id>`; a conflict stops the
  mission until you retry the task (`r`), which rebuilds it on top of the merged work.
- Every role's output is a markdown artifact in the project's notes folder
  (`Seraph Missions/…`), so the whole trail is readable in Obsidian. `a` shows it.
- At a gate: `y` approve, `e` request changes (sent back to the PO, the tech lead or the
  developers), `x x` cancel. `⏎` opens any role's worker, `v` its diff.
- `R` assigns a model to each role, for example Opus for the PO, Haiku for analysts and a
  different provider for the reviewer. Developers and the tester run in **test** mode:
  edits plus test and build commands only (`go test`, `npm test`, `pytest`, …).
- Todos on the todo board start missions. `n` on the board still summons a single
  worker for small things.
- When the mission is accepted, `w` releases it: validator, merge into the base branch, push.

A mission runs many agent sessions, so it costs a multiple of a single worker.

## Projects and the todo board

A **project** groups the repositories you work on and the Obsidian folder that holds their notes:

```sh
seraph project add DIKO -repo ~/code/diko -repo ~/code/diko-api \
  -notes "/mnt/c/Users/me/Vault/DIKO" -desc "B2C shop" -agent claude -parallel 2
seraph project use DIKO        # or press g in the TUI
```

- The board shows only the current project's workers (`◈` in the header, `g` to switch, `*` for all).
- Workers start in the project's repo and get the notes folder as an extra directory
  (`--add-dir`), with an instruction to read the relevant notes before they start.
- On the projects screen (`g`), `o` opens the notes folder in Obsidian; `o` on the board opens the notes browser.

Press `t` for the project's **todo board**: `TODO → QUEUED → DOING → REVIEW → DONE`.

- `n` adds a todo (title, details, repo, agent, priority); `e` edits it.
- `⏎` processes a todo now: a worker starts on its own branch and the card moves to DOING.
- `u` queues a todo, `U` queues every open one. The scheduler picks queued todos by priority
  and never runs more than the project's `parallel` limit at once.
- When a worker finishes the card moves to REVIEW: `a` accepts it (DONE), `r` retries on the
  same branch, `<`/`>` move cards by hand, `⏎` opens the worker's transcript.
- In plan review, `t` sends the planned tasks to the todo board instead of starting them.

```sh
seraph todo add -prio 2 -queue "Add a /health endpoint"
seraph todo list
```

## Notes and diffs

**Notes (`o`)**: browse the markdown of the current project: its Obsidian notes folder and the
`.md` files in its repositories (README, docs). The list filters as you type (`/`); the preview
renders markdown in Seraph's colours, hides frontmatter (tags show in the header), turns
`[[wikilinks]]` into bold labels and lets you follow them (`l`). `o` opens the note in Obsidian.
Folders exported by graphify are skipped.

Agent replies in the session transcript are rendered as markdown too.

**Diff (`v` on the board or todo board, `ctrl+g` in a session)**: everything a worker changed
since its branch left the base: changed files with `+/-` counts, coloured hunks with line numbers,
the worker's commits and untracked files. If the worktree was released, the diff comes from the
branch.

**Ask the agent about a change**: `?` on a hunk (or `a` for the whole file) sends your question,
with the hunk attached, to the worker's own conversation. It runs **read-only** (Claude: read
tools only; Cursor: `--mode ask`) and **nothing is committed**; the session keeps its status. The
answer streams into the transcript and `esc` takes you back to the diff.

## MCP servers

Press `c` on the board (or pick **C · MCP** in the menu) to manage MCP servers:

- **Browse registry** searches the official MCP Registry. Pick a server, choose how to run it
  (npm via `npx`, PyPI via `uvx`, Docker, or a remote HTTP/SSE endpoint), fill in the keys it
  needs, and choose whether Claude, Cursor, Codex or all of them get it.
- Installing downloads the server, runs a real MCP handshake and lists its tools.
- **Installed** shows every server with its status and tools: `t` tests again, `1`/`2`/`3` toggle
  Claude/Cursor/Codex, `d d` removes it.

Seraph writes servers to Claude's user scope (`claude mcp add-json -s user`), to
`~/.cursor/mcp.json` and to Codex (`codex mcp add`), so workers and your own sessions see the
same servers. Its own list lives in SQLite under `~/.seraph`.

The same from the shell:

```sh
seraph mcp search github
seraph mcp add io.github.domdomegg/filesystem-mcp
seraph mcp add <name> -e API_KEY=... -no-cursor -no-codex
seraph mcp list | test <name> | rm <name>
```

## Logo

The board and the start screen show the SERAPH mark: slanted blade letters inside an orbit ring,
built in with a pixel glitch, with a spinning star circling the ring. `seraph logo style line`
switches to the alternative mark (thin rounded letters with a comet running along a line);
`seraph logo style orbit` switches back. `SERAPH_LOGO=orbit|line` overrides the setting for one run.

Servers you added directly in Claude Code (`claude mcp add`), Cursor or Codex show up under
**◇ added outside Seraph**: `t` tests one, `i` imports it so Seraph manages it and `1`/`2`/`3`
share it with the other agents (`seraph mcp import <name>|all` on the command line).
Claude's *local* (per-directory) servers are flagged, because workers run in worktrees and
do not load them until you add them to the user scope. Tokens in URLs are always masked.

Agents in `safe` mode cannot use MCP tools that need permission (Claude refuses them in
headless mode). Either run the worker in `confirm` mode so it asks you, or press `a` on a
server to **trust** it (`seraph mcp trust <name>`): workers then use all of its tools without
asking. Read-only roles never get them. `ctrl+y` in a worker's window changes that
worker's mode for its next message.

## Storage

Everything Seraph knows lives in **SQLite** at `~/.seraph/seraph.db` (WAL mode, file mode 0600):
sessions, their event logs, MCP servers, settings and a small cache. Older JSON files are
imported automatically on first start.

Several Seraph processes can share it: a worker started with `seraph run` in one terminal
shows up live on the board in another. Each process writes a heartbeat for the workers it
runs; a worker whose process died is marked stopped, and stopping a worker that belongs to
another process asks that process to stop it.

**Redis is optional.** When enabled it carries live updates between Seraph processes
(pub/sub instead of polling) and caches registry searches and agent versions:

```sh
seraph redis up          # start redis:7-alpine in Docker and use it
seraph redis status      # version, URL, number of Seraph keys
seraph redis set <url>   # use an existing Redis instead
seraph redis down        # stop it; Seraph falls back to SQLite only
seraph db                # database path and counts
```

`SERAPH_REDIS_URL` overrides the stored setting.

## How it works

- Each worker gets a worktree at `~/.seraph/worktrees/<repo>-<hash>/<id>` on
  branch `seraph/<id>` off your current HEAD. Workers are told to commit there;
  merge or open a PR from that branch when you are happy.
- Follow-ups resume the agent's own conversation (`--resume`) in the same worktree.
- Approval modes: **safe** (Claude `acceptEdits`; Cursor without `--force`)
  and **yolo** (Claude `bypassPermissions`; Cursor `--force`). The planner always
  runs read-only.
- Sessions and event logs live in `~/.seraph/seraph.db` (`SERAPH_HOME` to override).
- Workers are child processes of the Seraph process that started them: quitting it stops them (resume later with `r`).

## Emblem

The startup emblem (`internal/logo/logo.png`) was made with CHARAT
(© 2024 CHARAT). Check CHARAT's terms of use before distributing or using it commercially.

## Documentation

The code carries no comments by design. Package, function and architecture docs,
decisions (ADR) and the progress log live in the Obsidian vault folder
`A_OFFICAL/Seraph`. Regenerate the code map (graphify: AST graph, `graph.html`,
collapsible tree, Obsidian notes and canvas) with:

```sh
./scripts/graphify-sync.sh   # needs: uv tool install graphifyy
```

## License

[MIT](LICENSE) © 2026 Fikv. The emblem image (`internal/logo/logo.png`) is not covered by the MIT
license; it is subject to CHARAT's terms.
