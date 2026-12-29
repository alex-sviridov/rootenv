ifneq (,$(wildcard ./.env))
    include .env
    export
endif

.PHONY: cluster cluster-delete dev frontend check-context sandbox labs-sync labs-test

# Local development: a k3d cluster in Docker. kind cannot run pods with user namespaces.
cluster:
	k3d cluster create rootenv --no-lb --k3s-arg --disable=traefik@server:0 --wait

# Deletes the local database too.
cluster-delete:
	k3d cluster delete rootenv

# Deploys to the k3d cluster, again on every change, and forwards ports for Vite.
dev:
	skaffold dev -p local --port-forward=user --cleanup=false

frontend:
	cd services/frontend && npm install && npm run dev

# Uses the current kubectl context. KUBE_CONTEXT must name it, so a deploy never
# lands in the wrong cluster.
check-context:
	@test -n "$(KUBE_CONTEXT)" || { echo "KUBE_CONTEXT is not set, see .env.default"; exit 1; }
	@current=$$(kubectl config current-context); \
	test "$$current" = "$(KUBE_CONTEXT)" || { echo "current context is '$$current', expected '$(KUBE_CONTEXT)'"; exit 1; }

sandbox: export SKAFFOLD_DEFAULT_REPO = $(SANDBOX_REPO)
sandbox: check-context
	skaffold run --cache-artifacts=false

# Loads labs without a deploy. Needs scripts/.env.
labs-sync:
	python3 ./scripts/labs-sync.py labs/definitions/

# Needs Docker and: pip install -r labs/tests/requirements.txt
labs-test:
	python3 -m pytest scripts
	python3 ./scripts/labs-sync.py --verify labs/definitions/
	python3 -m pytest labs/tests
