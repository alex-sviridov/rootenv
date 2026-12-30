---
name: Relay WebSocket interface
description: Relay contracts with the frontend, operator and deployment — update whenever they change
type: reference
---

# Relay Interface

Full description: `services/relay/README.md`. Contracts other modules depend on:

## Frontend
- Terminal: `/relay/exec/<attempt>/<asset>/`, for a VM `/relay/console/<attempt>/<asset>/`; grades: `/relay/grade/<attempt>/`.
- The token goes in the `pb_auth` cookie (path `/relay/`), set before connecting and deleted on sign-out. **Never send it as a message**: relay-exec types every message into the shell.
- A refused connection fails before the upgrade, so the browser sees only close code 1006. Code 1011 means the session failed.
- A VM has one console: a second connection closes the first with code 1000. Never reconnect automatically.
- Resize frame (ignored by the console): `\x01`, columns, rows (uint16 little-endian).

## labenv-operator
- Lab pods and VirtualMachineInstances are named `a-<attempt>-<asset>` in the labs namespace.
- `LabEnvironment` is namespaced, named after the attempt, and has `status.passedExercises []string`. relay-grader owns this field through a merge patch on the status subresource; the operator must keep it.

## Deployment
- relay-grader: one replica, `Recreate`. Its port 8081 has no authentication, so a NetworkPolicy must allow only relay-exec.
- `terminationGracePeriodSeconds` must exceed `RELAY_DRAIN_TIMEOUT`.
