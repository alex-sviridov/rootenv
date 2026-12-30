# Architecture

Rootenv is a web platform for interactive Linux learning. Users browse labs, start an isolated temporary environment on Kubernetes and work in it through a browser terminal.

## Components

| Service | Tech | Responsibility |
|---|---|---|
| frontend | Vue.js | Lab catalog, terminal, lab content |
| backend | PocketBase | Users, lab catalog, attempt records |
| attempt-controller | Go | Creates a `LabEnvironment` for each attempt and copies its status back to the backend |
| labenv-operator | Go (controller-runtime) | Creates the pods or virtual machines, Service and NetworkPolicy of each `LabEnvironment` |
| relay-exec | Go | Browser terminal: checks access and runs a shell in the lab pod, or opens the console of a virtual machine, through the Kubernetes API. Also connects to virtual machines over SSH |
| relay-grader | Go | Finds completed tasks in the terminal output and the state of servers |

The platform runs in the `rootenv-infra` namespace. `LabEnvironment` objects and lab pods live in `rootenv-labs`. The reasons are in [ADR 0002](adr/0002-two-namespaces-and-shared-relay.md).

## Diagram

```mermaid
graph TD
    Browser -->|HTTPS| backend
    Browser -->|WSS| relay-exec
    Browser -->|WSS| relay-grader
    relay-exec -->|check session and attempt owner| backend
    relay-grader -->|check session and attempt owner| backend
    relay-exec -->|terminal output| relay-grader
    relay-grader -->|run checks| relay-exec
    relay-exec -->|exec| pods[Lab pods]
    relay-grader -->|passed exercises| LabEnvironment
    attempt-controller -->|watch attempts, update state| backend
    attempt-controller -->|create, delete, watch| LabEnvironment
    labenv-operator -->|reconcile| LabEnvironment
    labenv-operator -->|create| pods
```

## Key Flows

**Start a lab**
1. The frontend creates an attempt in the backend.
2. attempt-controller creates a `LabEnvironment` with the attempt's ID as its name.
3. labenv-operator creates a NetworkPolicy, a headless Service and one pod or virtual machine per asset. If the namespace quota is full, it reports `NoCapacity` and tries again.
4. attempt-controller copies the status to the attempt record, and the frontend shows it.

**Connect to a terminal**
1. The frontend opens a WebSocket to `/relay/exec/<attempt>/<asset>/`. The session token is in a cookie.
2. relay-exec checks with the backend that the session is valid and that the attempt belongs to the user.
3. relay-exec starts a shell in the pod `a-<attempt>-<asset>`.

For a virtual machine the URL starts with `/relay/console/`, and relay-exec connects to its serial console through KubeVirt. The reasons are in [ADR 0003](adr/0003-virtual-machines-with-kubevirt.md). With `/relay/ssh/` it logs in to the machine over SSH, see [ADR 0004](adr/0004-ssh-to-virtual-machines.md).

**Stop a lab**
1. The user stops the attempt, or its time runs out.
2. The `LabEnvironment` is deleted, and Kubernetes deletes everything that belongs to it.

## Security Boundaries

- Services have Roles in single namespaces and no ClusterRoles. An administrator is needed only to install the CRD and the namespaces.
- Pods of one attempt can reach each other and nothing else. From outside only relay-exec can connect to them, to port 22 of virtual machines. DNS is allowed for the whole namespace by the deployment.
- Lab pods have no Kubernetes token, and root in a lab is an unprivileged user on the node.
- Virtual machines run in pods that are not root and follow the same network rules.
- relay-exec can run commands in every lab pod use every console and log in to every virtual machine, so it is the most sensitive service.
- The private SSH key is known only to relay-exec and labenv-operator. Machines get the public part.
- The `environment` field of a lab is never sent to the frontend.

## Deployment

Rootenv runs on an existing Kubernetes cluster, see [ADR 0001](adr/0001-deploy-to-an-existing-cluster.md). It is installed with the Helm chart in [`deploy/chart`](../deploy/chart/README.md). An HTTPRoute sends `/api/` to the backend, `/relay/` to the relay and everything else to the frontend.

- backend keeps its data on a PersistentVolume and runs as one replica.
- relay-grader keeps state in memory and runs as one replica.
- frontend and relay-exec can run as several replicas.
