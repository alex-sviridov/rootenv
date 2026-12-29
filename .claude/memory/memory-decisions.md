# Project-wide Decisions

Decisions are recorded as ADRs in `docs/adr/`; read them before touching deployment, operator or relay code.
- 0001: deploy to an existing cluster (Helm, Gateway API, no Traefik; k3d only for local development, kind cannot run user namespaces)
- 0002: two namespaces (`rootenv-infra`, `rootenv-labs`) and a shared relay

Learned the hard way:
- PocketBase never answers 401 to an expired or revoked token: lists are empty, records are 404, subscriptions go silent. Long-running clients must log in again on a schedule; attempt-controller does it with every new subscription (5 minutes).
- Saving a user's password in PocketBase, even the same one, revokes their tokens. `scripts/service-account.py` therefore saves only on a mismatch.
- `make manifests` in the operator writes the CRD and Role into `deploy/chart`; do not edit them there.
