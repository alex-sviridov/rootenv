# Rootenv

Hands-on Linux labs in the browser, on your own Kubernetes cluster.

A user picks a lab and gets a small set of Linux machines in seconds. The instructions are next to the terminal, and completed tasks are ticked off automatically. When the time is up, the machines are deleted.

<!-- TODO: add demo.gif here -->

- **Nothing to set up for users:** a browser is enough.
- **Isolated:** a lab cannot reach other labs, the platform or the internet, and root in a lab is not root on the node.
- **Containers or real machines:** a lab can use virtual machines when it needs systemd, SELinux or a reboot.
- **Your own content:** a lab is one YAML file with the instructions and the list of machines.
- **Self-hosted:** the data stays in your cluster.

> Rootenv is a personal project under active development, not a hardened product. Anyone who can open the site can register and start labs.

## Try it on your computer

You need Docker, [k3d](https://k3d.io), [Skaffold](https://skaffold.dev), `kubectl`, `helm` and `make`.

```bash
make dev
```

This creates a small Kubernetes cluster in Docker, builds rootenv and installs it. The first run takes several minutes.

Open https://localhost:8443 and register. The browser warns about the certificate, because it is self-signed: accept it.

Labs with virtual machines need `make dev VM=1`, which also installs [KubeVirt](https://kubevirt.io). Give Docker at least 8 GB of memory. The machines are slow, because they are emulated. Run `make dev-delete` first if you have a cluster from an older version of rootenv.

`make dev-delete` removes everything, including the database.

## Install into a cluster

You need Kubernetes 1.33 or newer and a Gateway (Gateway API) that serves your domain.

1. Describe your cluster in `deploy/values.yaml`:

   ```yaml
   route:
     enabled: true
     parentRefs:
       - {name: public, namespace: gateway}
     hostnames: [rootenv.example.com]
   ```

2. Install:

   ```bash
   helm upgrade --install rootenv deploy/chart -n rootenv-infra --create-namespace -f deploy/values.yaml
   ```

Labs with virtual machines also need KubeVirt in the cluster; the lab `ex342/nfsdebug11` is one of them.

The [chart's README](deploy/chart/README.md) has the full requirements, upgrades, passwords and removal.

## Add your own lab

Put a YAML file into `labs/definitions/`. The format is described in [labs/README.md](labs/README.md). `make dev` loads new labs into the local cluster.

## How it works

```mermaid
flowchart LR
    Browser -->|web UI| frontend
    Browser -->|accounts, labs| backend
    Browser -->|terminal| relay-exec
    relay-grader -->|completed tasks| Browser
    relay-exec -->|terminal output| relay-grader
    backend -->|started labs| attempt-controller
    attempt-controller --> labenv-operator
    labenv-operator -->|creates| lab[Lab machines]
    relay-exec -->|shell, console or SSH| lab
```

| Service | What it does |
|---|---|
| `frontend` | Web interface (Vue.js) |
| `backend` | Accounts, labs and history (PocketBase) |
| `attempt-controller` | Notices that a user started or stopped a lab and tells Kubernetes |
| `labenv-operator` | Creates and deletes the machines of a lab |
| `relay-exec` | Connects the browser terminal to a machine |
| `relay-grader` | Recognises completed tasks in the terminal output |

More in [docs/architecture.md](docs/architecture.md); the reasons behind the main decisions are in [docs/adr](docs/adr).

## Development

`make dev` keeps running and applies your changes: the web interface updates at once, other services are rebuilt.

| Command | What it tests |
|---|---|
| `make e2e` | The whole site in a real browser; needs a running `make dev` and Node.js. `make e2e VM=1` includes a lab with virtual machines |
| `make labs-test` | Labs and their machine images |
| `make backend-test` | What users may do with attempts, against a real PocketBase |

Each service has its own unit tests in its folder.

The PocketBase dashboard is at https://localhost:8443/_/. The login is `admin@rootenv.local`, and this command prints the password:

```bash
kubectl --context k3d-rootenv -n rootenv-infra get secret rootenv-credentials -o jsonpath='{.data.admin-password}' | base64 -d
```

Use k3d, not kind: kind cannot run the user namespaces that isolate labs.

| Folder | Contents |
|---|---|
| `services/` | Source code of the services |
| `labs/` | Labs, their machine images and tests |
| `deploy/chart/` | Helm chart |
| `scripts/` | Loading labs and other tools |
| `docs/` | Architecture and decisions |

## Plans

- SSH to virtual machines, for a terminal of any size
- More labs for certification exams
- Monitoring with Prometheus and Grafana
- Backups and disaster recovery in AWS

Details are in [GitHub Issues](../../issues).

## License

[GPLv3](LICENSE)
