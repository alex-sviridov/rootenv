# ADR 0001: Deploy to an existing cluster

- **Status:** accepted
- **Date:** 2026-12-29

## Context

The repository created its own clusters: Terraform for a Hetzner VM with k3s, k3d for local work, and a script that installed Traefik. The manifests depended on those clusters, down to the storage class and the Traefik namespace. A real cluster with Cilium and Gateway API is now available.

## Decision

- The repository starts from a working cluster and never provisions servers. It installs into the current kubectl context.
- One Helm chart replaces the Kustomize base and overlays. Environments differ only in their values files.
- External traffic goes through Gateway API, with static HTTPRoutes attached to a Gateway that already exists. Traefik is no longer used.
- Creating users and loading labs become Jobs in the chart.
- Local development uses a disposable k3d cluster, created by one command without extra components. Skaffold deploys the same chart. Development never touches a real cluster: it gets only released images. A Vite pod does the job of the Gateway: it serves the frontend over HTTPS with a self-signed certificate and passes requests to the services. kind was rejected: it cannot run pods with user namespaces.

## Consequences

- Cluster setup, DNS and TLS are the cluster owner's responsibility.
- Gateway API has no portable equivalent of Traefik `forwardAuth`, so relay access checks move into the relay ([ADR 0002](0002-two-namespaces-and-shared-relay.md)).
- The chart uses only standard NetworkPolicies, so it does not depend on the CNI. Public ports are open to every source, because a standard policy cannot name the Cilium Gateway; the services behind them check access themselves.

## Implementation status

Done. The old provisioning (Terraform, k3d with Traefik, Kustomize) is removed.
