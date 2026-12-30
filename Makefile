.PHONY: dev dev-delete e2e labs-sync labs-test

# Local development at https://localhost:8443: a k3d cluster in Docker, updated on every
# change. kind cannot run pods with user namespaces.
dev:
	k3d cluster list rootenv >/dev/null 2>&1 || k3d cluster create rootenv --no-lb --k3s-arg --disable=traefik@server:0 --wait
	skaffold dev --port-forward=user --cleanup=false

# Deletes the local cluster with its database.
dev-delete:
	k3d cluster delete rootenv

# Goes through the site in a real browser. Needs a running `make dev` and Node.js.
e2e:
	cd services/frontend && npm ci && npx playwright install chromium && npx playwright test

# Loads labs without a deploy. Needs scripts/.env.
labs-sync:
	python3 ./scripts/labs-sync.py labs/definitions/

# Needs Docker and: pip install -r labs/tests/requirements.txt
labs-test:
	python3 -m pytest scripts
	python3 ./scripts/labs-sync.py --verify labs/definitions/
	python3 -m pytest labs/tests
