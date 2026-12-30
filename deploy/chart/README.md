# rootenv chart

Installs rootenv into an existing cluster.

## Requirements

- Kubernetes 1.33 or newer, with nodes that support user namespaces (Linux 6.3+, containerd 2.0+)
- a CNI that enforces NetworkPolicy
- a StorageClass for the database
- a Gateway (Gateway API) with DNS and TLS already set up, to publish rootenv
- an administrator for the first install: the chart contains a CRD and creates the namespace for labs

rootenv itself runs with Roles in the labs namespace only.

## Install

Write the settings of your cluster to `deploy/values.yaml` (ignored by git):

```yaml
route:
  enabled: true
  parentRefs:
    - {name: public, namespace: gateway, sectionName: https}
  hostnames: [rootenv.example.com]
```

```bash
helm upgrade --install rootenv deploy/chart -n rootenv-infra --create-namespace -f deploy/values.yaml
```

The Gateway must accept routes from the release namespace. All settings are described in [`values.yaml`](values.yaml).

The Job `labs-sync-<revision>` creates the service account and loads the labs after every install and upgrade. Labs are part of its image.

> **Registration is open:** anyone who can reach the site can create an account and start labs.

## Virtual machines

Labs with `type: vm` need [KubeVirt](https://kubevirt.io) 1.10 or newer and nodes with `/dev/kvm`. rootenv does not install KubeVirt. When it is there, turn the feature on:

```yaml
labs:
  virtualMachines: true
```

If Cilium replaces kube-proxy, it also needs `socketLB.hostNamespaceOnly=true`; otherwise the machines may not reach DNS.

Disks of machines are more than 1 GB. A node downloads each one once, and the first lab there waits for it. A machine also needs a few hundred MB of memory more than the lab asks for: mind that in `labs.quota`.

relay-exec logs in to the machines with an SSH key that the chart creates and keeps on upgrades. With tools that only render the chart, create it yourself and set `labs.sshKeySecret`:

```bash
ssh-keygen -t ed25519 -N '' -f key
kubectl create secret generic rootenv-vm-key -n rootenv-infra --type=kubernetes.io/ssh-auth --from-file=ssh-privatekey=key
```

## Upgrade

Helm never updates CRDs, so apply them first:

```bash
kubectl apply --server-side --force-conflicts -f deploy/chart/crds
helm upgrade rootenv deploy/chart -n rootenv-infra -f deploy/values.yaml
```

Open terminals survive an upgrade: an old relay-exec pod stays in `Terminating` until its last terminal closes, at most `relay.drainSeconds`.

`image.tag` is `latest` by default, which is the last release. For repeatable installs pin it to a release, for example `v0.1.0`.

## Passwords

The chart generates passwords and keeps them on upgrades. This needs access to the cluster while rendering. With Argo CD or `helm template`, create a Secret yourself and set `credentials.existingSecret`.

Changing the admin email adds a second superuser. Delete the old one in the PocketBase dashboard.

## Uninstall

```bash
helm uninstall rootenv -n rootenv-infra
```

This deletes the labs namespace with all running labs. The database (PVC `backend-data`) and the CRD stay; delete them by hand if you do not need them.
