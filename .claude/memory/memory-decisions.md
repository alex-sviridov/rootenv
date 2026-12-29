# Project-wide Decisions

Decisions are recorded as ADRs in `docs/adr/`; read them before touching deployment, operator or relay code.
- 0001: deploy to an existing cluster (Helm, Gateway API, no Traefik, no cluster provisioning)
- 0002: two namespaces (`rootenv-infra`, `rootenv-labs`) and a shared relay
