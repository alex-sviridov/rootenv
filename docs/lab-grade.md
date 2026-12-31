# Lab Grading

How exercises embedded in lab content get checked automatically, end to end: from the YAML source an author writes, through PocketBase and the Kubernetes operator, to the live check of a student's terminal or server.

## Overview

```
lab YAML (```exercise blocks)
   │  labs-sync.py: extract + validate + rewrite placeholders
   ▼
PocketBase `labs.exercises` field (id, description, type, asset?, path?, template)
   │  attempt-controller: copy into LabEnvironment CRD
   ▼
LabEnvironment.spec.exercises
   │  read by relay-grader
   ▼
relay-grader ── grades against ──► terminal output streamed from relay-exec
   │         └─ saves passed exercises to LabEnvironment.status.passedExercises
   │
   ▼
frontend WebSocket (/relay/grade/<attemptID>/) — gray/green badges, pass counts
```

Two things move independently at runtime:
- **Terminal output** flows from relay-exec (which proxies the student's shell) to relay-grader over an internal, unauthenticated (NetworkPolicy-scoped) TCP connection.
- **Grades** flow from relay-grader to the browser over the existing PocketBase-authenticated WebSocket, pushed on connect and again every time a grade changes.

## Authoring an exercise

Exercises are embedded directly in a task's markdown as a fenced code block with the info-string `exercise`:

````markdown
```exercise
description: Create /tmp/labfile owned by bob
type: term
asset: server-0
template:
chown\s+bob\s+/tmp/labfile
```
````

Field rules:

- **`description`** — required. Shown to the student as the exercise's label.
- **`type`** — required. `term` searches the terminal's output. `check` runs a script in the server, see [labs/README.md](../labs/README.md#exercises-auto-grading) and [ADR 0005](adr/0005-exercises-that-check-the-server.md).
- **`asset`** — optional. When present, must match a `name` in the lab's `environment.assets[]`; the exercise is only checked against that asset's terminal output. When omitted, the exercise is lab-wide — it's satisfied if the pattern appears in *any* asset's output.
- **`template`** — required, and always the last field. For `type: term`, this is **a regular expression matched against the student's terminal output** — not a shell command relay-grader executes. It's satisfied once the pattern appears anywhere in that asset's recent scrollback. Field order otherwise doesn't matter (the parser scans for the four labels by line prefix), and `template:` can span multiple lines — everything from that line to the closing fence is the pattern body verbatim, so multi-line regexes don't need YAML block-scalar syntax.

A task's markdown may contain zero, one, or several exercise blocks. Other fenced blocks (` ```bash `, etc.) are untouched — only the exact `exercise` info-string is matched.

See [`labs/README.md`](../labs/README.md) for the full lab YAML schema this fits into.

## Sync-time processing

`labs-sync.py` (invoked on every backend startup, and via `--verify` for local validation) does three things with exercise blocks:

1. **Extracts and numbers them.** Each exercise gets an ID `"<task#>.<exercise#>"` — the task's 1-indexed position in `content`, a dot, then the exercise's 1-indexed position within that task (resetting per task). The 3rd exercise in the 2nd task is `"2.3"`.
2. **Validates `asset` references.** If a block names an `asset`, it must match a real asset in the same lab's `environment.assets[]` — otherwise sync fails.
3. **Rewrites the stored content.** Before uploading to PocketBase, each exercise block's body is replaced with a placeholder containing only `id` and `description` — `type`, `asset`, `path`, and `template` never leave the source YAML or reach the frontend:

   ````markdown
   ```exercise
   id: 2.3
   description: Create /tmp/labfile owned by bob
   ```
   ````

   The frontend renders this placeholder as a badge (gray = not yet passed, green = passed) using only the `id` to look up its grade.

The full exercise list (`id`, `description`, `type`, `asset`, `path`, `template`) is stored separately as an `exercises` field on the `labs` PocketBase collection — never exposed through `labs_userview`, the collection the frontend actually queries.

## Provisioning: from PocketBase to a running grader

1. **attempt-controller** copies `labs.exercises` into the `LabEnvironment` custom resource's `spec.exercises`, the same way it copies `spec.assets`.
2. **relay-grader** reads `spec.exercises` when the first terminal or browser of an attempt connects.

relay-exec and relay-grader are shared by all attempts. `RELAY_GRADER_ADDR` tells relay-exec where to send terminal output.

## Runtime: how a keystroke becomes a passed exercise

**Streaming terminal output (relay-exec → relay-grader).** Each terminal has its own TCP connection to relay-grader: a JSON line naming the attempt and asset, then a copy of the raw output. If relay-grader is slow or down, output is dropped, because **a terminal must never be affected by grading.** The student may then have to repeat a command to pass an exercise.

**Grading (relay-grader).** For each terminal, relay-grader strips ANSI escape codes, splits the output into lines and keeps the last 10 complete ones. Whenever a line is completed, every exercise that has not passed yet and applies to that asset is matched against these lines.

**Checking the server (relay-grader → relay-exec).** For every server with open `check` exercises relay-grader keeps a request to relay-exec, `GET /checks/<attempt>/<asset>`, as long as the attempt has a terminal or browser connected. relay-exec runs the scripts in the server and answers with a line for each exercise that passes. If the connection is lost or the server is not ready, relay-grader tries again every two seconds. It disconnects when all checks of the server have passed.

**Grades are sticky.** A passed exercise stays passed, even when the matching text scrolls away. Passed exercises are saved to the `LabEnvironment` status and survive a relay-grader restart. If saving fails, it is retried every two seconds.

**Delivering grades (relay-grader → frontend).** The existing PocketBase-authenticated WebSocket at `/relay/grade/<attemptID>/` sends the full `{"<exerciseId>": true|false, ...}` map as soon as a client connects, and again — a fresh full map, not a diff — every time any exercise's grade changes. The frontend's `useGraderConnection` composable already treats every incoming message as a wholesale replacement of its local grade state, so this "push on every change" behavior required no frontend changes to support.

## The final check

A lab may also have a `finalCheck` that runs once, after the student has finished the lab. It has nothing to do with exercises, which stop being graded at that moment: the result goes to `LabEnvironment.status.finalCheck`, and attempt-controller copies it to `attempts.final_check` in PocketBase, where the page reads it. See [ADR 0007](adr/0007-final-check.md).

## Design constraints worth knowing

- **No auth on the relay-exec → relay-grader link.** Anyone who can reach relay-grader's internal port can pass exercises for any attempt, so a NetworkPolicy must allow only relay-exec.
- **One relay-grader replica.** Terminals and browsers of an attempt must reach the same process. Attempts do not share locks or buffers, so a slow client affects only its own attempt.
- **No auth on the relay-grader → relay-exec link either.** It can only run the checks that the lab defines, but a NetworkPolicy must still allow only relay-grader.
