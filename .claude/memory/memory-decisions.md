# Project-wide Decisions

Decisions are recorded as ADRs in `docs/adr/`; read them before touching deployment, operator or relay code.
- 0001: deploy to an existing cluster (Helm, Gateway API, no Traefik; kind cannot run user namespaces)
- Development happens only in the local k3d cluster (`make dev`). A real cluster gets released images through Helm; no development deploys and no development registry there
- 0002: two namespaces (`rootenv-infra`, `rootenv-labs`) and a shared relay

Learned the hard way:
- PocketBase never answers 401 to an expired or revoked token: lists are empty, records are 404, subscriptions go silent. Long-running clients must log in again on a schedule; attempt-controller does it with every new subscription (5 minutes).
- Saving a user's password in PocketBase, even the same one, revokes their tokens. `scripts/service-account.py` therefore saves only on a mismatch.
- `make manifests` in the operator writes the CRD and Role into `deploy/chart`; do not edit them there.
- CI: `images.yml` is the only workflow that publishes. It builds every image of `docker-bake.hcl` together, for amd64 and arm64, after the browser tests; the other workflows only check. `skaffold.yaml` lists the same images with `frontend-dev` instead of `frontend`; add a new service to both.
- `images.yml` scans everything in the images, also third-party binaries. Accept a finding only in `.trivyignore.yaml`, for one file and with `expired_at`.
- Images are built in CI without a cache: a cached `apk upgrade` layer would never get security updates.
