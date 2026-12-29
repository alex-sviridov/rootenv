# LinuxLab Architecture

Web interface for interactive Linux learning — browse labs, provision a terminal, follow content in the browser.

## Components
- **Frontend** (`/services/frontend`) — Vue.js; see [frontend.md](frontend.md)
- **Backend** (`/services/backend`) — PocketBase; see [backend.md](backend.md)
- **Relay** (`/services/relay`) — browser terminal over Kubernetes exec, and grading; see [relay.md](relay.md)
- **Attempt controller** (`/services/attempt-controller`) — creates a `LabEnvironment` per attempt, copies its status back
- **Operator** (`/services/labenv-operator`) — creates the pods, Service and NetworkPolicy of a `LabEnvironment`
- **Labs** (`/labs`) — YAML definitions synced into PocketBase on startup; see [labs.md](labs.md)
- **Deployment** (`/deploy`) — Kubernetes manifests for an existing cluster; decisions in `docs/adr/`

## Labs Format
- Subdirectories = groups; YAML filename (no extension) = slug. E.g. `labs/rhcsa/rhcsa-lab1.yaml` → slug `rhcsa-lab1`, group `rhcsa`
- YAML keys: `meta` (name, description), `content` (tasks with title+markdown), `environment` (server defs, never sent to frontend)

## Data Flow
```
Browser ──HTTPS──► PocketBase  (auth, labs, attempts)
        ──WSS───► relay-exec ──checks access──► PocketBase
                             ──exec───────────► lab pod
                             ──output─────────► relay-grader
attempt-controller ──► LabEnvironment ──► labenv-operator ──► lab pods
```

## Key Constraints
- One active attempt per user at a time
- Decommission + re-provision always creates a new attempt record
- Attempt records are denormalized (lab details copied at provision time)
- `environment` never exposed to frontend
- Platform in `rootenv-infra`, labs in `rootenv-labs`; no ClusterRoles at runtime (ADR 0002)
- Only relay-exec may exec into lab pods
- relay-exec is stateless and runs several replicas; relay-grader keeps state in memory and runs one
- Lab definitions live in repo; PocketBase synced on every startup
