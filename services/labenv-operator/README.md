# labenv-operator

Turns a `LabEnvironment` into a running lab. For each one it creates, in the same namespace:

- a NetworkPolicy, so that the assets of an attempt reach only each other;
- a headless Service, which gives every pod a short DNS name such as `bastion`;
- one pod per asset, or one KubeVirt `VirtualMachineInstance` with a Secret for cloud-init if the asset has `type: vm`. Both are named `a-<attempt>-<asset>`; relay-exec relies on this name.

All of them are owned by the `LabEnvironment` and disappear with it. The operator deletes the `LabEnvironment` when its TTL runs out.

The operator works in one namespace and has no cluster-wide permissions. `make manifests` generates its Role and the CRD into the Helm chart, [`deploy/chart`](../../deploy/chart).

## Status

| Phase | Meaning |
|---|---|
| `Pending` | no pod is ready yet; reason `NoCapacity` on an asset means that the namespace quota is full, and the operator keeps trying |
| `Degraded` | some pods are ready |
| `Ready` | all pods are ready |
| `Failed` | a pod stopped, for example because its `setup` script failed, or the lab has an invalid or too high limit; the `Ready` condition tells which |

A virtual machine is ready as soon as it runs. Its console shows the boot and gives a prompt after the `setup` script has succeeded; if the script fails, the machine turns itself off. See [ADR 0003](../../docs/adr/0003-virtual-machines-with-kubevirt.md). A login over SSH before that ends with status 75, which relay-exec understands as "try again", see [ADR 0004](../../docs/adr/0004-ssh-to-virtual-machines.md).

`status.passedExercises` and `status.finalCheck` belong to relay-grader. The operator does not change them. It does nothing with `spec.finished` and `spec.finalCheck` either; the CRD only makes sure that a finished lab stays finished, see [ADR 0007](../../docs/adr/0007-final-check.md).

## Flags

| Flag | Default | Description |
|---|---|---|
| `--labs-namespace` | required | namespace with lab environments |
| `--cluster-domain` | `cluster.local` | DNS domain of the cluster |
| `--max-lab-cpu` | `2` | CPU limit for all assets of one lab together |
| `--max-lab-memory` | `4Gi` | memory limit for all assets of one lab together |
| `--virtual-machines` | `false` | allow assets with `type: vm`; needs KubeVirt in the cluster |
| `--ssh-key-file` | empty | private SSH key of relay-exec; its public part is allowed to log in to virtual machines, required for them |
| `--metrics-bind-address` | `0` | address for plain HTTP metrics; `0` disables them |
| `--health-probe-bind-address` | `:8081` | address for health probes |
| `--leader-elect` | `false` | keep only one replica active |

Images of labs that are built in this repository are looked up in `/etc/lab-images`, one file per image.

## Requirements

- a CNI that enforces NetworkPolicy, and a policy in the labs namespace that allows DNS;
- nodes that support user namespaces, because lab pods use `hostUsers: false`.

## Development

```bash
make test                 # runs against a real API server (envtest)
make manifests generate   # after changing the types or RBAC markers
```
