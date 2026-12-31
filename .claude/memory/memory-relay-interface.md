---
name: Relay WebSocket interface
description: Relay contracts with the frontend, operator and deployment — update whenever they change
type: reference
---

# Relay Interface

Full description: `services/relay/README.md`. Contracts other modules depend on:

## Frontend
- Terminal: `/relay/exec/<attempt>/<asset>/`, for a VM `/relay/ssh/<attempt>/<asset>/` or `/relay/console/<attempt>/<asset>/`; grades: `/relay/grade/<attempt>/`.
- The token goes in the `pb_auth` cookie (path `/relay/`), set before connecting and deleted on sign-out. **Never send it as a message**: relay-exec types every message into the shell.
- A refused connection fails before the upgrade, so the browser sees only close code 1006. Code 1011 means the session failed, 4001 that the user has finished the lab (also for a new terminal, right after the upgrade).
- A VM has one console: a second connection closes the first with code 1000. Never reconnect automatically.
- The browser sends its size right after connecting; over SSH the relay waits up to 1 s for it.
- Resize frame (ignored by the console): `\x01`, columns, rows (uint16 little-endian).

## labenv-operator
- Lab pods and VirtualMachineInstances are named `a-<attempt>-<asset>` in the labs namespace.
- Over SSH relay-exec sends the name `a-<attempt>-<asset>` as the command. For checks it logs in as root and sends `a-<attempt>-<asset> check`, then a script through stdin. The VM answers with status 75 ("try again") if it has another name or setup is not done. relay-exec reads `spec.assets[].user` and `protocols`; an empty user is `root` on both sides.
- `LabEnvironment` is namespaced, named after the attempt, and has `status.passedExercises []string`. relay-grader owns this field through a merge patch on the status subresource; the operator must keep it. The same goes for `status.finalCheck`.
- The relays watch `labenvironments` with `fieldSelector=spec.finished=true`. It works only with the selectable field in the CRD, so the CRD must be applied before the relays are updated.

## Deployment
- relay-grader: one replica, `Recreate`. Its port 8081 has no authentication, so a NetworkPolicy must allow only relay-exec.
- relay-exec: port 8081 (`/checks/<attempt>/<asset>`) runs the `check` exercises of a server for relay-grader. `POST /final/<attempt>/<check>/<script>` on the same port runs a script of the final check, only when `spec.finished` is set. It has no authentication either; a NetworkPolicy must allow only relay-grader.
- One SSH key per installation (`rootenv-ssh-key`), mounted by relay-exec and labenv-operator. The policy `labs-ssh` lets only relay-exec reach port 22 of VMs.
- `terminationGracePeriodSeconds` must exceed `RELAY_DRAIN_TIMEOUT`.
