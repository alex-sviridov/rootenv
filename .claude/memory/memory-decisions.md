# Project-wide Decisions

Decisions are recorded as ADRs in `docs/adr/`; read them before touching deployment, operator or relay code.
- 0001: deploy to an existing cluster (Helm, Gateway API, no Traefik; kind cannot run user namespaces)
- Development happens only in the local k3d cluster (`make dev`). A real cluster gets released images through Helm; no development deploys and no development registry there
- 0002: two namespaces (`rootenv-infra`, `rootenv-labs`) and a shared relay
- 0003: KubeVirt VMs next to containers, chosen per asset; terminal through the serial console
- 0004: SSH to VMs from relay-exec directly, not through KubeVirt; the user comes from the lab
- 0005: `check` exercises run a script in the server through relay-exec, over exec or SSH as root; no sidecar, no inotify
- 0006: `extraDisks` of VMs are KubeVirt `emptyDisk`s, attached before cloud-init; their size is added to the ephemeral-storage limit
- 0007 (the web page is missing): `finalCheck` of a lab; finishing is final, relay-grader runs it, the result is kept in `attempts.final_check`
- PocketBase releases moved from GitHub to https://ganigeorgiev.com/pocketbase/pocketbase/releases. Dependabot does not follow them; the weekly image scan does the reminding.

Learned the hard way:
- PocketBase answers 401 to an expired or revoked token (since 0.42), even on public endpoints and on sign-in, but an open subscription just goes silent. Never send an old token when signing in. Long-running clients must log in again on a schedule; attempt-controller does it with every new subscription (5 minutes).
- Saving a user's password in PocketBase, even the same one, revokes their tokens. `scripts/service-account.py` therefore saves only on a mismatch.
- `make manifests` in the operator writes the CRD and Role into `deploy/chart`; do not edit them there.
- CI: `images.yml` publishes all images, `vm-images.yml` the disks of virtual machines under their own version; both only for a `v*` tag. `images.yml` builds every image of `docker-bake.hcl` together, for amd64 and arm64, after the browser tests; the other workflows only check. `skaffold.yaml` lists the same images with `frontend-dev` instead of `frontend`; add a new service to both.
- `images.yml` scans everything in the images, also third-party binaries. Accept a finding only in `.trivyignore.yaml`, for one file and with `expired_at`.
- Images are built in CI without a cache: a cached `apk upgrade` layer would never get security updates.
