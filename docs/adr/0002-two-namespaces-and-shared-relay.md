# ADR 0002: Two namespaces and a shared relay

- **Status:** accepted, partly implemented
- **Date:** 2026-12-29

## Context

The operator creates a namespace for every lab attempt, with its own `relay-exec`, `relay-grader`, Role and Ingresses. This requires broad ClusterRoles, including `escalate` on roles, and adds two pods to every attempt.

## Decision

### Namespaces

- `rootenv-infra` holds the platform. `rootenv-labs` holds `LabEnvironment` objects and lab pods. Both names are configurable.
- `LabEnvironment` becomes a namespaced resource. The platform runs with Roles only. An administrator is still needed at install time for the CRD and the namespaces.
- Pods are named `a-<attempt>-<asset>`. One headless Service per attempt, together with pod `hostname`, `subdomain` and `dnsConfig.searches`, keeps short names such as `ssh bastion` working.
- A NetworkPolicy per attempt selects pods by the `rootenv.io/attempt` label.
- `ownerReferences` replace namespace deletion for cleanup.
- `rootenv-labs` has one shared quota. The operator enforces the limit per lab and reports lack of capacity in the status.

### Relay

- `relay-exec` and `relay-grader` are shared by all attempts and run in `rootenv-infra`.
- The relay validates the session cookie and the attempt owner against PocketBase itself. `relay-authenticator` is removed.
- `relay-exec` runs two or more replicas without sticky sessions. On update, an old pod stops taking connections and exits when its last terminal closes. The drain timeout is configurable and covers the longest lab.
- `relay-grader` keeps its state in memory, so it runs as one replica with the `Recreate` strategy. Passed exercises are saved to `status.passedExercises` of the `LabEnvironment` so that they survive a restart.

## Alternatives

**A relay per attempt.** This is possible without ClusterRoles, using a Role with `resourceNames` for each attempt. A compromised relay would then reach one lab instead of all of them. We chose the shared relay because the operator no longer has to manage roles, routes and relay deployments, and attempts need no extra pods.

## Consequences

- A compromised `relay-exec` can reach every running lab.
- If a relay pod crashes, its terminals close. Lab pods and their files are not affected.
- The connection limit per user applies to each relay replica separately.
- The scope of a CRD cannot be changed, so the old CRD must be deleted and created again.
- Several installations can share a cluster if each has its own pair of namespaces. They share one version of the CRD.

## Keeping a per-attempt relay possible

This may be needed if the platform opens to untrusted users. To keep the change small:

- the attempt ID is explicit in URLs, in the protocol between `relay-exec` and `relay-grader`, and in state keys;
- an optional `RELAY_ATTEMPT_ID` limits a relay to one attempt;
- access checks stay inside the relay;
- pod names stay predictable, so that a Role can list them in `resourceNames`.

## Implementation status

- Done: the shared relay with its own access checks, the namespaced CRD, the operator and `attempt-controller`. `relay-authenticator` is removed.
- To do: the deployment. Until then the manifests in `deploy/` do not produce a working system: the shared relay, the `rootenv-labs` namespace and the new Roles are missing.

## To verify

- Cilium Gateway keeps open WebSockets alive while a relay pod is terminating.
