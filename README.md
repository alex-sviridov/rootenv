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

Rootenv installs into a Kubernetes cluster you already have.

See the [chart's README](deploy/chart/README.md) for requirements, installation, upgrades and settings. In short:

```bash
helm upgrade --install rootenv deploy/chart -n rootenv-infra --create-namespace -f deploy/values.yaml
```

### Deploy from source

You need `kubectl`, `helm`, `make`, Docker and [Skaffold](https://skaffold.dev).

```bash
cp .env.default .env      # set KUBE_CONTEXT, and SANDBOX_REPO if you push images
vi deploy/values.yaml     # settings of your cluster, see the chart's README
```

| Command | What it does |
|---|---|
| `make dev` | builds images locally and deploys them; the cluster must see your local images |
| `make dev-polling` | same, and redeploys on every change |
| `make sandbox` | builds images, pushes them to `SANDBOX_REPO` and deploys; run `docker login` first |

Each one refuses to run unless the current kubectl context is `KUBE_CONTEXT`.

## Repository layout

```
.
├── services/        # platform services 
├── deploy/chart/    # Helm chart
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