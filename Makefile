ifneq (,$(wildcard ./.env))
    include .env
    export
endif

.PHONY: check-context dev dev-polling sandbox sandbox-deploy bootstrap dbusers-init labs-sync labs-test

sandbox: export SKAFFOLD_DEFAULT_REPO = $(SANDBOX_REPO)

# Every target that touches a cluster uses the current kubectl context.
# KUBE_CONTEXT must name it, so a deploy never lands in the wrong cluster.
check-context:
	@test -n "$(KUBE_CONTEXT)" || { echo "KUBE_CONTEXT is not set, see .env.default"; exit 1; }
	@current=$$(kubectl config current-context); \
	test "$$current" = "$(KUBE_CONTEXT)" || { echo "current context is '$$current', expected '$(KUBE_CONTEXT)'"; exit 1; }

dev: check-context
	skaffold run --cache-artifacts=false

dev-polling: check-context
	skaffold dev --cleanup=false --trigger=polling

sandbox: check-context
	skaffold run -p sandbox --cache-artifacts=false

sandbox-deploy: check-context
	kubectl apply -k deploy/overlays/sandbox/

bootstrap: check-context
	kubectl wait --for=condition=Available deployment/backend -n rootenv-infra --timeout=90s
	$(MAKE) dbusers-init
	$(MAKE) labs-sync

dbusers-init: check-context
	python3 ./scripts/dbusers-init.py

labs-sync:
	python3 ./scripts/labs-sync.py labs/definitions/

# Needs Docker and: pip install -r labs/tests/requirements.txt
labs-test:
	python3 -m pytest scripts
	python3 ./scripts/labs-sync.py --verify labs/definitions/
	python3 -m pytest labs/tests
