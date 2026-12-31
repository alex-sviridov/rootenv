---
description: Key architectural and implementation decisions made for the relay module
paths:
  - "relay/*"
---

# Relay Decisions

_Record decisions here as they are made — include what was decided, why, and what alternatives were rejected._

## Shared relay (2026-12-29, ADR 0002)

- **Access check before the upgrade**, using the `pb_auth` cookie. The former first WebSocket message with the token is gone: relay-exec would now type it into the shell.
- **No `RELAY_SKIP_AUTH`.** In a shared relay it would open every lab. Tests use a fake `Authorizer`.
- **Pings every 30s** keep proxies from closing idle terminals and detect dead clients.
- **Raw bytes after a JSON header** on the exec → grader link. JSON chunks corrupted UTF-8 characters split between reads.
- **Grader uses plain HTTP to the Kubernetes API** for the same reason as relay-exec, binary size.
- **A bad task never passes** but does not stop grading of the others.

## relay-exec — Binary Size & Performance

- **No `kubernetes.Clientset`:** `exec/kube.go` builds the pod exec URL manually (`/api/v1/namespaces/{ns}/pods/{pod}/exec?...`) instead of using `kubernetes.Clientset` + `kubernetes/scheme` + `corev1.PodExecOptions`. Those packages register all 30+ API group types at init time, adding ~12 MB to the binary. Only `k8s.io/client-go/rest` and `k8s.io/client-go/tools/remotecommand` are imported.
- **Transport cached at startup:** `KubeExecer` calls `spdy.RoundTripperFor(cfg)` once in `NewKubeExecer` and stores `host`, `transport`, `upgrader`. Each `Exec` call reuses them via `remotecommand.NewSPDYExecutorForTransports` — avoids re-parsing TLS config per session.
- **Build flags:** both Dockerfiles use `-ldflags="-s -w"` (strip debug info + DWARF). Result: 37 MB → 14 MB (62% reduction). Both Dockerfiles now use `golang:1.26-alpine` (was `1.24` in `exec/Dockerfile`).
- **`LOG_LEVEL` env:** relay-exec now reads `LOG_LEVEL=debug` (matching relay-ssh). Wired into `slog.HandlerOptions.Level`.

## Console of virtual machines (2026-12-30, ADR 0003)

- `Console` implements the same `Execer` as `KubeExecer`, so `Backend.Serve` and the copy to the grader are shared. No KubeVirt client library: one WebSocket to the API server.
- The client must be limited to HTTP/1.1, otherwise it negotiates HTTP/2 and the upgrade fails.
- KubeVirt drops the TCP connection without a WebSocket close when another viewer connects or the machine stops. That is a normal end (code 1000), not an error.
- The guest shell prints `ESC[?2004h` and window titles; the grader strips them.

## One SPDY transport per terminal (2026-12-30)
client-go's SPDY round tripper keeps its connection in a field and is not safe for simultaneous use. A shared one made about 5% of terminals fail with "Timeout occurred" when ten were opened at once, and could connect a user to another user's shell. Build the executor inside `Exec`; `TestKubeExecer_never_mixes_up_terminals` guards this.

## SSH to virtual machines (2026-12-30, ADR 0004)
- `Execer` gets a `Target` (namespace, attempt, asset) because SSH needs the parts for the DNS name.
- Clear the connection deadline **before** starting the shell: a session that ends at once closes the connection, and `SetDeadline` would then hide its result.
- Always read stdin, also without a session. A blocked reader leaves WebSocket pings unanswered, and the session is closed after 30 s.
- An exit by signal counts as a lost connection: a reboot kills the shell before the connection closes.
- All VMs accept the same key, and addresses are reused. Never open a shell without naming the machine (`startShell`), or a reconnect may end in the lab of another user.

## Checks in lab servers (2026-12-30, ADR 0005)
- relay-grader asks, relay-exec runs: only the grader knows that somebody is watching, and only relay-exec may exec.
- `StreamWithContext` returns while client-go may still write to stdout. Never hand it an `http.ResponseWriter`: a late write crashes the whole process. Read through a pipe, with a limit, because the student is root and can flood the output.
- One loop with one `stat` per server; a loop per exercise used most of a 100m container.
- The loop in the server stops when its stdin ends. Never close stdin early, and never let it run without `cat` at the end.
- The script goes through stdin and the environment, not through arguments: other users can read those.
- IDs printed by the loop are not trusted; `attempt.pass` accepts only `check` tasks of that server.

## Final check (2026-12-31, ADR 0007)
- `Sessions.start` puts the session into the map first and asks the watcher afterwards; the watcher remembers a lab first and calls `Close` afterwards. Keep both orders, or a terminal can stay open in a finished lab.
- The watcher does not stop on SIGTERM: a draining relay-exec keeps terminals for hours.
- After every interruption the watcher lists again instead of resuming, so it needs no bookmarks and no handling of expired versions.
- Only an exit status is a result. A signal over SSH means a reboot, everything else a lost connection: both are tried again.
- Over SSH stdin of a script stays open, so a script for `sh` must end with `exit`.
- `Backend.acquire` puts the attempt into the map before it asks `Finished`, for the same reason as `Sessions.start`.
- relay-grader treats 404 from relay-exec as "the lab is gone": the scripts of a finished lab do not change.
- `k3d image import` may report success without importing (containerd image store). `docker save --platform ... | docker exec -i <node> ctr -n k8s.io images import -` works.
