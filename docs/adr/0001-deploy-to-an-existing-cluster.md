# ADR 0001: Deploy to an existing cluster

- **Status:** accepted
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
- The chart uses only standard NetworkPolicies, so it does not depend on the CNI. Public ports are open to every source, because a standard policy cannot name the Cilium Gateway; the services behind them check access themselves.

## Implementation status

- Done: Terraform, k3d, Traefik and Kustomize are removed; the Helm chart with Gateway API routes and the Job that creates the service account and loads labs.
- To do: local development without a Gateway.
