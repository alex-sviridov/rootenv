# Rootenv

> Self-hosted platform for on-demand, isolated Linux learning environments on Kubernetes. Runs on your own cluster, light on resources, with no external dependencies — bring your own labs and own your data.

Rootenv provisions ephemeral lab environments on demand — each lab runs fully isolated, accessible through a browser-based terminal with built-in task tracking. Drop it onto your Kubernetes cluster, add your own labs, and run a full Linux training platform on hardware you control.

<!-- TODO: add demo.gif here -->

## What it does

- Click a lab → get a fully provisioned environment in seconds
- Each lab is fully isolated: network policy, resource limits, user namespaces
- Access via browser-based terminal — no local setup required
- Labs are defined declaratively in YAML and loaded into the platform
- Environments self-destruct after configurable TTL

## Architecture

Rootenv consists of the following services:

- **frontend** — web UI for browsing labs and launching environments
- **backend** — REST API and lab metadata store (PocketBase)
- **attempt-controller** — creates `LabEnvironment` objects in Kubernetes when a lab is provisioned, then syncs their status back to the database
- **labenv-operator** — watches `LabEnvironment` objects and creates the pods, Service and NetworkPolicy of each lab
- **relay-exec** — browser terminal: checks the user's access, then connects the WebSocket to a lab container through `kubectl exec`; shared by all labs
- **relay-grader** — tracks completed tasks from the terminal output

See [docs/architecture.md](docs/architecture.md) for detailed design and trade-offs.

```mermaid
flowchart LR

User[User Browser] --> Frontend

Frontend --REST--> Backend
Backend[(Backend)] --> attempt-controller
attempt-controller --> Kubernetes_API
Kubernetes_API --> labenv-operator
labenv-operator --reconcile--> assets
relay-exec --k8s exec--> assets
relay-exec --check access--> Backend
relay-exec --terminal\noutput--> relay-grader

subgraph rootenv-labs
assets@{ shape: procs, label: "Lab Pods\n(assets)"}
end

Frontend --[WebSocket]\nterminal--> relay-exec
relay-grader --[WebSocket]\nassertion\nresults--> Frontend
```

## Tech stack

- **Kubernetes** — orchestration and isolation primitives (NetworkPolicies, RBAC, user namespaces)
- **Go** — all the services
- **PocketBase** — `backend` (embedded DB + REST API)
- **Vue.js** — `frontend` (JS)
- **Skaffold** — development workflow

## Quickstart

Rootenv installs into a Kubernetes cluster you already have. This repository does not create one.

> **The manifests do not produce a working system right now.** The services already follow [ADR 0002](docs/adr/0002-two-namespaces-and-shared-relay.md), but the deployment does not: it will be replaced by a Helm chart. The steps below describe the old manifests, which need Traefik.

### Cluster requirements

- Traefik with its CRDs: in `kube-system` for the `dev` overlay, in `traefik-system` for `sandbox`
- a CNI that enforces NetworkPolicy
- a StorageClass named `local-path`
- cluster-admin rights for the installation

You also need `kubectl`, `make`, Python 3 with PyYAML and, to build images, Docker and [Skaffold](https://skaffold.dev).

### Install

```bash
# Set KUBE_CONTEXT, and SANDBOX_REPO if you push images
cp .env.default .env
vi .env

# Set the PocketBase URL and admin credentials
cp scripts/.env.example scripts/.env
vi scripts/.env

PASS=password123
kubectl create secret generic attempt-controller-secrets -n rootenv-infra --from-literal ATTEMPT_CONTROLLER_BACKEND_USERNAME=attempt-controller@example.local --from-literal ATTEMPT_CONTROLLER_BACKEND_PASSWORD=$PASS --dry-run=client -o yaml > deploy/base/50-attempt-controller-secrets.yaml
```

Deploy with one of these. Each one refuses to run unless the current kubectl context is `KUBE_CONTEXT`.

| Command | What it does |
|---|---|
| `make dev` | builds images locally and deploys them; the cluster must see your local images |
| `make dev-polling` | same, and redeploys on every change |
| `make sandbox` | builds images, pushes them to `SANDBOX_REPO` and deploys; run `docker login` first |

Then create the users and load the labs:

```bash
make bootstrap
```

## Repository layout

```
.
├── services/        # platform services 
├── deploy/          # Kubernetes manifests and deployment configs
├── labs/            # lab definitions (YAML) and lab base images
│   ├── definitions/ # YAML lab definitions to be loaded into the backend
│   └── images/      # Dockerfiles for lab base images
├── scripts/         # operational scripts
├── docs/            # architecture and operational documentation
├── skaffold.yaml    # development workflow
```

## Status

This is an active personal project exploring patterns in self-service infrastructure, multi-tenant isolation on Kubernetes, and ephemeral environment management. Not production-hardened.

## Roadmap

Tracked in [GitHub Issues](../../issues). Major directions:

- VM-based labs with Kata Containers
- Lab content for variosus certification tracks
- Hybrid deployment model: on-prem Kubernetes runtime with AWS-based backup, observability, and DR
- Centralized observability via Prometheus + Grafana

## License

[GNUv3](LICENSE)