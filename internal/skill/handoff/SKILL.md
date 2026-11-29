---
name: seraph-handoff
description: Work in small, documented micro-tasks with a handoff journal so another agent or model can continue without losing context. Use for any multi-step coding task, when you may hit usage limits, and always when you take over unfinished work from another agent.
---

# Handoff journal

Any agent may stop at any moment: a usage limit, a crash, a stop from the user. Another agent, often a different model from a different provider, then continues from what you leave behind. Its only knowledge is the workspace and your journal. Write the journal so that a capable stranger can pick up the work in one read.

## The journal file

Keep the journal at `{{JOURNAL}}`. It lives outside the repository: never commit it and never copy it into the repo.

Use exactly this structure:

```markdown
# Goal
One or two sentences: what "done" means for the whole task.

## Micro-tasks
- [x] 1. Short imperative step (files: a.go, b.go)
- [ ] 2. Next step ← now
- [ ] 3. Step after that

## Changes
- 1: a.go: added X because Y. b.go: renamed Z, callers updated.

## Decisions and gotchas
- Chose A over B because C.
- `make test` needs the DB running; use `go test ./internal/...` instead.

## Next step
The exact next action, concrete enough to start without re-reading the code: file, function, what to change, how to verify.
```

## Rules

1. Plan before you touch code. Read enough to understand the task, then write Goal and Micro-tasks.
2. Make micro-tasks small. Each one covers a single concern, takes roughly 5-15 minutes, and leaves the code building. It names the files it touches. Split anything bigger.
3. Update the journal after every micro-task, before you start the next one. Tick the box, add a Changes line (file: what and why), and rewrite Next step. Do it at once, not at the end: the end may never come.
4. Mark the current micro-task with `← now`. If you discover new work, add it as a micro-task instead of doing it silently.
5. Record what is not obvious from the diff. Keep decisions and their reasons, dead ends you ruled out, commands that work or fail, and environment quirks. Do not paste code: the diff already has it.
6. Keep it short and factual. Write one line per item and use no prose paragraphs. Remove stale items from Next step and keep the history in Changes.

## Taking over from another agent

When the journal already exists or you are told you take over:

1. Read the journal first, then check the real state: `git status`, `git diff`, `git log --oneline` for the branch.
2. Trust the code over the journal. If they disagree, fix the journal before continuing.
3. Do not redo ticked micro-tasks. Continue with the one marked `← now` or the first unticked one.
4. Add a line under Changes: `- handoff: continued by <you> after <reason>`.
5. Keep the same structure and rules for the rest of the work.

## Finishing

When all micro-tasks are ticked, verify the whole task: build, tests, the original request. Set Next step to `none, done`. Then give your final answer with a short summary built from the Changes section.
