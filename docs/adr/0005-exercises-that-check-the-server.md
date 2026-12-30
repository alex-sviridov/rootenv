# ADR 0005: Exercises that check the server

- **Status:** accepted, implemented for containers
- **Date:** 2026-12-30

## Context

Exercises of type `term` search the terminal's output for a pattern. They see what the student typed, not what came of it: `echo chown bob file` passes, and so does a command that failed. Editing a file in vim leaves nothing to search for.

## Decision

A second type, `check`, runs a script inside the server. The exercise passes when the script succeeds.

````markdown
```exercise
description: Create /tmp/labfile owned by bob:wheel
type: check
asset: server-0
path: /tmp/labfile
template:
[ "$(stat -c %U:%G /tmp/labfile)" = bob:wheel ]
```
````

- With `path` the script runs about a second after the file changes, so the student sees the result at once. Without it the script runs every five seconds, for the state of services or users.
- At least five seconds pass between two runs of a script, so frequent changes do not load the server. A change during this pause is checked right after it.
- The script also runs five seconds after the lab's page is opened. What changed while nobody was watching counts too. It does not run at once, or reloading the page would get around the pause.
- A script has ten seconds. A passed exercise stays passed.

### How it runs

```
relay-grader ──GET /checks/<attempt>/<asset>──► relay-exec ──exec──► loop in the server
             ◄────────IDs of passed exercises──            ◄─stdout──
```

- relay-grader keeps one connection per server with open checks while the lab's page or a terminal is open, and connects again if it is lost.
- relay-exec stays the only service that runs commands in labs. It takes the scripts from the `LabEnvironment`, so relay-grader cannot make it run anything else.
- The loop is a shell script sent through `exec`. It ends when the connection does. Images need `sh` and the usual `stat`, `head`, `cat`, `sleep` and `timeout`.
- One loop serves all exercises of a server and looks at their files with one `stat`. With ten exercises a loop for each took 91m CPU while nothing changed, one loop takes 14m. Scripts run one after another, so a slow one delays the others.
- relay-exec reads at most 4 KB of output per connection: a student who is root can write to the loop's output.
- The script runs as the user of the image, root in all our labs: `exec` cannot choose one. To check as somebody else, the script calls `su bob -c '...'`.

## Alternatives

- **A sidecar.** To see the server's files it needs a shared process namespace, and then the server's own command is not process 1. `busybox init` in `ubuntu-sshd` refuses to start. It would not work for virtual machines.
- **inotify.** It needs a program in every image and architecture, loses a file that an editor replaces, and cannot watch one that does not exist yet. Comparing inode and change time every second needs nothing. It misses files that come and go within a second, or within the five seconds after a run.
- **An agent with a metrics port.** Labs would need an open port, which the student sees and firewalld closes.

## Consequences

- A student who is root can make any check pass, and can see commands of a running script in `ps`. The same was true for `term`. It affects only their own attempt.
- A script must be quick, and must not wait for input or change the server.
- For a directory only its own list of files is watched, not the content of the files.
- relay-exec needs `get` on `labenvironments` in every installation.
- Port 8081 of relay-exec has no authentication. A NetworkPolicy must allow only relay-grader.

## Not done yet

Virtual machines: `labs-sync --verify` refuses `check` for them. The plan is a login over SSH ([ADR 0004](0004-ssh-to-virtual-machines.md)) as root, only for checks, also when the student is an ordinary user.
