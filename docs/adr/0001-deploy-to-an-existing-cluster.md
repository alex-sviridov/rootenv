# ADR 0001: Deploy to an existing cluster

- **Status:** accepted, partly implemented
- **Date:** 2026-12-29

## Context

The repository created its own clusters: Terraform for a Hetzner VM with k3s, k3d for local work, and a script that installed Traefik. The manifests depended on those clusters, down to the storage class and the Traefik namespace. A real cluster with Cilium and Gateway API is now available.

## Decision

- The repository starts from a working cluster and never creates one. It installs into the current kubectl context.
- One Helm chart replaces the Kustomize base and overlays. Environments differ only in their values files.
- External traffic goes through Gateway API, with static HTTPRoutes attached to a Gateway that already exists. Traefik is no longer used.
- Creating users and loading labs become Jobs in the chart.
- Local development works on any cluster through Skaffold and port-forwarding, without a Gateway.

## Consequences

- Cluster setup, DNS and TLS are the cluster owner's responsibility.
- Gateway API has no portable equivalent of Traefik `forwardAuth`, so relay access checks move into the relay ([ADR 0002](0002-two-namespaces-and-shared-relay.md)).
- Traffic from the Cilium Gateway and to the API server needs `CiliumNetworkPolicy`. The chart must make these policies optional for clusters with another CNI.

## Implementation status

- Done: Terraform, k3d and the Traefik install script are removed.
- To do: Helm chart, Gateway API routes, bootstrap Jobs. Until then the Kustomize manifests still need Traefik.
