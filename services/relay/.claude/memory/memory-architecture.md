---
description: Non-obvious architectural details and invariants for the relay module
paths:
  - "relay/*"
---

# Relay Architecture

_Record non-obvious structural details, invariants, and design constraints here as they are discovered._

## relay-exec goroutine model

`Backend.Serve` runs 3 goroutines per session:
1. **exec goroutine** — calls `Execer.Exec`; sends result to `execDone` buffered chan, then closes `stdoutW`
2. **stdout→WS goroutine** — reads from `stdoutR` pipe in a 32 KB loop, writes each chunk as a binary WS message; signals `stdoutDone` on exit
3. **WS→stdin goroutine** — reads WS messages; decodes `\x01`+4-byte resize frames into `resizeCh` (cap 1, a newer size replaces an unread one); writes everything else to `stdinW`; on exit calls `defer cancel()` + `defer stdinW.Close()` + `defer close(resizeCh)`

`Serve` blocks on `<-execDone` then `<-stdoutDone`. The WS-read goroutine is intentionally not waited on — it exits on its own once the WS conn is closed.

**Critical invariant:** the WS-read goroutine calls `cancel()` on exit. This propagates WS disconnect to the exec context, causing a well-behaved `Execer` to return. Without this, a hanging pod process would keep the session alive until the HTTP server shut down.

**Resize channel:** capacity 1; an unread size is replaced by the newer one (last resize wins).

**File layout:** `exec/backend.go` — `Execer` interface + `Backend.Serve`; `exec/kube.go` — `KubeExecer` (real k8s), `podExecURL`, `chanSizeQueue`.

## Forwarder (relay-exec → relay-grader)

One `Forwarder` and one TCP connection per terminal session, so a noisy terminal fills only its own queue (64 chunks). `Send` never blocks and drops when the queue is full; `Close` does not wait. Never make either of them block.

## relay-grader locking

`Backend.mu` guards only the map of attempts and their reference counts. Each `attempt` has its own lock, held during store and client writes. That is acceptable because it delays only that attempt. State is dropped when the last terminal and browser connection of an attempt closes, and is loaded again from the `LabEnvironment` on next use.
