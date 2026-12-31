# relay

Connects the browser to lab environments over WebSocket. Two services share one codebase and serve all lab attempts:

- **relay-exec** opens a shell in a lab pod, or the console of a virtual machine, through the Kubernetes API, and connects to virtual machines over SSH. It keeps no state, so it can run in several replicas.
- **relay-grader** checks exercises against live terminal output and the state of lab servers. It keeps state in memory, so it must run as **one replica**.

See [ADR 0002](../../docs/adr/0002-two-namespaces-and-shared-relay.md) for the reasons behind this design.

## Access checks

Every connection is checked before the WebSocket upgrade:

1. The attempt and asset names in the URL must match a strict pattern, because they become part of pod names and API paths.
2. The `pb_auth` cookie must hold a valid PocketBase token.
3. The attempt must belong to that user.
4. The `Origin` must match the request's host or `RELAY_ALLOWED_ORIGINS`.

There is no way to turn these checks off. One user can have up to 16 connections per route and replica.

| Status | Meaning |
|---|---|
| 400 | invalid attempt or asset name |
| 401 | missing or invalid token |
| 403 | attempt of another user, foreign origin, or an attempt this relay does not serve |
| 429 | too many connections |
| 502 | PocketBase is unavailable |

## relay-exec

**URL:** `/relay/exec/<attempt>/<asset>/`

Runs `/bin/sh` in the pod `a-<attempt>-<asset>`. The client sends terminal input as is, except for one control frame:

| First byte | Length | Meaning |
|---|---|---|
| `\x01` | 5 bytes | resize: columns, then rows, both uint16 little-endian |

**URL:** `/relay/console/<attempt>/<asset>/`

Connects to the serial console of the KubeVirt virtual machine `a-<attempt>-<asset>`. The protocol is the same, but resize has no effect. A machine has one console: a new connection closes the previous one with code 1000. After connecting, the relay sends `Ctrl+L`, because a console does not repeat old output.

**URL:** `/relay/ssh/<attempt>/<asset>/`

Logs in to the virtual machine over SSH, as the user from the attempt's `LabEnvironment`. The protocol is the same as for `exec`. While the machine does not accept logins, the relay says so in the terminal, drops input and tries again for up to 15 minutes, as long as the lab exists. See [ADR 0004](../../docs/adr/0004-ssh-to-virtual-machines.md).

**Finished labs.** When the user finishes a lab, its terminals close with code 4001, also those of other browsers and replicas, and a new one gets this code at once. PocketBase tells about new connections, and a watch on `LabEnvironment` objects about open ones. See [ADR 0007](../../docs/adr/0007-final-check.md).

Output is also copied to relay-grader when `RELAY_GRADER_ADDR` is set. Copying never slows a terminal down: if relay-grader is slow or down, the copy is dropped.

**Port 8081:** `GET /checks/<attempt>/<asset>`

Runs the `check` exercises of a server and answers with the ID of each one that passes, one per line, until the client disconnects. The scripts come from the attempt's `LabEnvironment`. **This port has no authentication. A NetworkPolicy must allow only relay-grader to reach it.** See [ADR 0005](../../docs/adr/0005-exercises-that-check-the-server.md).

**Port 8081:** `POST /final/<attempt>/<check>/<script>`

Runs one script of the final check, the one with this index (from 0), and waits for its end. It refuses labs that are not finished.

| Status | Meaning |
|---|---|
| 200 | `{"passed": true}` or `{"passed": false}`, taken from the exit status |
| 404, 409, 501 | no such script, the lab is not finished, or virtual machines are not enabled |
| 410 | the server has stopped, there will be no result |
| 502, 503, 504 | no result yet: try again |

## relay-grader

**URL:** `/relay/grade/<attempt>/`

Sends a JSON map of all exercises, `{"1.1": true, "1.2": false}`, on connect and after every change. Tasks come from `spec.exercises` of the attempt's `LabEnvironment`. Passed ones are saved to `status.passedExercises`, so they survive a restart. See [docs/lab-grade.md](../../docs/lab-grade.md).

**Final check.** When the user finishes a lab, exercises stop passing, and relay-grader runs the scripts of `spec.finalCheck` through relay-exec: servers at the same time, the scripts of one server one after another, at most 20 scripts in all labs together. It starts after three seconds and tries again for five minutes if a server does not answer. Every step is saved to `status.finalCheck`, so a new relay-grader continues where the old one stopped. Nobody has to be connected. See [ADR 0007](../../docs/adr/0007-final-check.md).

relay-exec sends output to a second port, one TCP connection per terminal: a JSON line `{"attempt":"...","asset":"..."}`, then raw bytes. **This port has no authentication. A NetworkPolicy must allow only relay-exec to reach it.**

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `RELAY_POCKETBASE_URL` | required | PocketBase base URL |
| `RELAY_LABS_NAMESPACE` | required | namespace with lab pods and `LabEnvironment` objects |
| `RELAY_LISTEN_PORT` | `8080` | HTTP port, also serves `/healthz` |
| `RELAY_DRAIN_TIMEOUT` | `30s` | how long open sessions may continue after SIGTERM |
| `RELAY_ALLOWED_ORIGINS` | empty | extra allowed origins, comma-separated |
| `RELAY_ATTEMPT_ID` | empty | serve only this attempt |
| `RELAY_GRADER_ADDR` | empty | relay-exec: `host:port` of relay-grader |
| `RELAY_CHECKS_PORT` | `8081` | relay-exec: port for running checks |
| `RELAY_CHECKS_URL` | empty | relay-grader: `http://host:port` of that port; without it `check` exercises and final checks cannot pass |
| `RELAY_SSH_KEY_FILE` | empty | relay-exec: private key for virtual machines; without it there is no `/relay/ssh/` |
| `RELAY_CLUSTER_DOMAIN` | `cluster.local` | relay-exec: DNS domain of the cluster |
| `RELAY_GRADER_INTERNAL_PORT` | `8081` | relay-grader: port for terminal output |
| `LOG_LEVEL` | `info` | `debug` for verbose logs |

`terminationGracePeriodSeconds` must be longer than `RELAY_DRAIN_TIMEOUT`. For relay-exec, set the timeout to the longest lab. For relay-grader, set it to `0s`: browsers reconnect by themselves.

## Kubernetes permissions

In the labs namespace only:

- relay-exec: `create` on `pods/exec`, `get`, `list` and `watch` on `labenvironments`, and `get` on `virtualmachineinstances/console` if virtual machines are enabled
- relay-grader: `get`, `list` and `watch` on `labenvironments`, `patch` on `labenvironments/status`

## Structure

```
cmd/            entry points of both services
exec/           shell in a pod, console and SSH of a virtual machine, checks, and the copy of output to relay-grader
grader/         task loading, matching and saving
pkg/finishedlabs/ watch for labs that their users have finished
pkg/pbclient/   access check against PocketBase
pkg/relaybase/  connection handling, configuration, graceful shutdown
```

## Tests

```sh
go test -race ./...
```
