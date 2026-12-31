.PHONY: dev dev-delete e2e labs-sync labs-test backend-test

# Local development at https://localhost:8443: a k3d cluster in Docker, updated on every
# change. kind cannot run pods with user namespaces. `make dev VM=1` also installs KubeVirt for
# labs with virtual machines; the API server options are for deploy/dev/kubevirt.yaml. The kubelet
# option keeps it from deleting images when the disk is almost full: they are not in any registry.
KUBEVIRT_VERSION := v1.10.0
KUBECTL := kubectl --context k3d-rootenv
dev:
	k3d cluster list rootenv >/dev/null 2>&1 || k3d cluster create rootenv --no-lb --wait \
		--k3s-arg --disable=traefik@server:0 \
		--k3s-arg --kube-apiserver-arg=feature-gates=MutatingAdmissionPolicy=true@server:0 \
		--k3s-arg --kube-apiserver-arg=runtime-config=admissionregistration.k8s.io/v1beta1=true@server:0 \
		--k3s-arg --kubelet-arg=image-gc-high-threshold=100@server:0
ifdef VM
	$(KUBECTL) apply --server-side -f https://github.com/kubevirt/kubevirt/releases/download/$(KUBEVIRT_VERSION)/kubevirt-operator.yaml
	$(KUBECTL) wait crd/kubevirts.kubevirt.io --for=condition=Established
	$(KUBECTL) apply -f deploy/dev/kubevirt.yaml
	$(KUBECTL) -n kubevirt wait kubevirt/kubevirt --for=condition=Available --timeout=15m
endif
	skaffold dev --port-forward=user --cleanup=false $(if $(VM),--profile vm)

# Deletes the local cluster with its database.
dev-delete:
	k3d cluster delete rootenv

# Goes through the site in a real browser. Needs a running `make dev` and Node.js. With VM=1 also
# goes through a lab with virtual machines.
e2e:
	cd services/frontend && npm ci && npx playwright install chromium && VM=$(VM) npx playwright test

# Loads labs without a deploy. Needs scripts/.env.
labs-sync:
	python3 ./scripts/labs-sync.py labs/definitions/

# Needs Docker and: pip install -r labs/tests/requirements.txt
labs-test:
	python3 -m pytest scripts
	python3 ./scripts/labs-sync.py --verify labs/definitions/
	python3 -m pytest labs/tests

# Needs Docker and: pip install -r labs/tests/requirements.txt
backend-test:
	python3 -m pytest services/backend/tests
