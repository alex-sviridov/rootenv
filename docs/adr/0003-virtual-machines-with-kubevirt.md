# ADR 0003: Virtual machines with KubeVirt

- **Status:** proposed, not implemented
- **Date:** 2026-12-30

## Context

Some labs need a real machine: systemd, SELinux, firewalld, kernel modules, LVM, a reboot. A container with user namespaces cannot offer that. Other labs only need a shell, and a container starts faster and costs less. A lab therefore chooses per server.

## Decision

### Lab definition

`environment.assets[].type` is `container` (default) or `vm`. Existing labs do not change.

```yaml
environment:
  assets:
    - name: server-0
      type: vm
      image: centos-stream9
      cpu: 1            # whole cores for a VM
      memory: 1536Mi    # what the guest sees
      disk: 5Gi         # how much the guest may write
      protocols: [console]
      setup: |
        systemctl enable --now nfs-server
```

- A VM offers only `console`, a container does not offer it. The CRD and `labs-sync --verify` both check this.
- `image` is looked up in the same `labs.images` map as today.
- `setup` keeps its meaning: it runs once as root, and a failed command stops the server.
- The terminal opens as root, like in a container.

### Operator

The operator creates a `VirtualMachineInstance`, not a `VirtualMachine`. Like a lab pod, it starts once, is never restarted and is deleted with its owner. It gets the pod's name, labels, `hostname`, `subdomain` and search domain, so the existing Service and NetworkPolicy cover it, and `ssh server-1` works between VMs and containers.

The operator writes the cloud-init data to a Secret, because inline data is limited in size and visible to everyone who can read the object. It needs only `create` on Secrets.

| Guest | Phase of the VM | Asset |
|---|---|---|
| booting, running `setup`, rebooting | `Running` | ready |
| `setup` failed: cloud-init prints its log to the console and powers off | `Succeeded` | stopped, the lab is `Failed` |
| powered off by the user, or evicted by the node | `Succeeded` or `Failed` | stopped, the lab is `Failed` |

**A VM is ready as soon as it runs.** The user watches it boot, and the login prompt appears only after `setup` has succeeded: a systemd drop-in holds the serial console until then, and then logs in as root. This needs nothing inside the image but cloud-init. A readiness probe through the QEMU guest agent was rejected: RHEL-family images forbid `guest-exec`, and every reboot would mark the lab as not ready.

### Console

- relay-exec gets a second route, `/relay/console/<attempt>/<asset>/`, next to `/relay/exec/`. It is the same Deployment with the same access checks. The browser picks the route from `protocols`, so the relay needs no lookup.
- The relay opens a WebSocket to `virtualmachineinstances/<name>/console` of the Kubernetes API, using the WebSocket library it already has. Its Role grows by one rule: `get` on that subresource. It cannot stop VMs or forward ports.
- After connecting, the relay sends `Ctrl+L`. The console does not repeat old output, so the screen would stay empty otherwise.

A serial console is a cable, not a session. This has two consequences:

- **One viewer.** KubeVirt closes the first connection when a second one opens. The frontend allows one console tab per server and does not reconnect by itself, or two windows would keep disconnecting each other.
- **Fixed size.** The console has no resize message. The guest sets 120×32 at login and the frontend shows exactly that. Asking the terminal for its size from the shell prompt was tried and swallowed typed input.

SSH will remove both limits later as one more protocol. Nothing here has to change for it.

### Isolation

- VMs run in `rootenv-labs` with containers. The namespace keeps the `baseline` Pod Security level: the pod around a VM is not root and has no capabilities except `NET_BIND_SERVICE`.
- The network rules are the same: servers of one attempt and DNS, nothing else.
- Guests are connected with `masquerade`, so every guest sees itself as `10.0.2.2`, while others see its pod address. Labs about DHCP, VLANs or bridges are not possible with this.
- KubeVirt itself runs privileged on the nodes. The cluster owner installs and updates it; the chart never does. rootenv still has no ClusterRoles.

### Capacity

The operator sets CPU, memory and `ephemeral-storage` limits, so `labs.quota` keeps working. A VM costs more than its `memory`: KubeVirt adds its own overhead to the pod. The limit for one lab counts what the guest sees, the quota of the namespace counts everything.

A guest that writes more than `disk` is evicted, and its lab fails. The size of the disk it sees comes from the image.

### Images

A VM disk is a container image with one file in `/disk` (`containerDisk`). It comes from a registry, is pulled and cached by the node like any other image, and every VM writes to its own temporary layer. No storage class and no CDI are needed.

- Start with the public images of `quay.io/containerdisks`, pinned by digest in `labs.images`. `centos-stream:9` has amd64 and arm64.
- Labs have no internet access, so missing packages must be in the image. `centos-stream:9` contains `nfs-utils`, but not `firewalld`, `lvm2` or `podman`. A lab that needs them needs our own image, built from the public one with `virt-customize` in an ordinary Dockerfile, without privileges. The build stage must be Fedora: on Debian it cannot set SELinux labels, and every VM would relabel its disk at boot.
- Own disks are not published with every release. They would be downloaded again after each one; they get their own version and change only when their content does.
- The download is large (1.2 GB for `centos-stream:9`) and happens once per node. The first lab on a new node waits for it, and its time already counts. If that becomes a problem, a DaemonSet can pull the images in advance.

### Deployment

One value, `labs.virtualMachines: false`, turns the feature on. It adds the KubeVirt rules to the two Roles and lets the operator watch VMs, which it cannot do in a cluster without KubeVirt. If it is off, a lab with a VM fails with a clear message.

The cluster needs:

- KubeVirt, and nodes with `/dev/kvm`;
- with Cilium replacing kube-proxy, `socketLB.hostNamespaceOnly=true`. Otherwise guests may not reach cluster services, including DNS.

### Development

`make dev` stays as it is. `make dev VM=1` also installs KubeVirt into the local cluster, with emulation instead of `/dev/kvm`.

On a Mac with Apple silicon KubeVirt asks for a CPU mode that emulation does not support. A `MutatingAdmissionPolicy` in `deploy/dev` adds a hook that changes it. The operator and the chart know nothing about it.

## Alternatives

- **One type for the whole lab.** Mixed labs, such as a VM with a container as a client, would be impossible.
- **Exec through the guest agent.** It has no terminal and is forbidden in RHEL-family images.
- **Disks from PVCs (CDI).** Cloning adds a component and depends on the storage class. It pays off for disks that outlive a lab, which we do not have.
- **A separate namespace for VMs.** It would need its own policies and quota, and would split attempts that mix both types.

## Consequences

- Boot takes longer than a container's start, and the user sees it.
- The grader reads kernel messages from the console too, and must learn to skip two more kinds of terminal control sequences that the CentOS shell prints (`ESC[?2004h` and window titles).
- Tests of labs run in Docker and cannot start VMs. VM labs are checked by hand at first.
- `setup` can be read by the user, who is root in the guest. It must not contain answers.

## Verified

Tested with KubeVirt 1.10 in k3d, with emulation, in a namespace with the policies and quota of the chart:

- a ServiceAccount with only `get` on the console can open it, others get 403;
- `centos-stream:9` boots with SELinux enforcing, and one VM mounts an NFS export of another by its short name;
- a VM reaches neither the Kubernetes API, the kubelet nor the internet, and another attempt cannot reach the VM;
- files and the console connection survive a reboot;
- a failed `setup` ends in `Succeeded`;
- CPU, memory and storage limits are counted by the quota;
- an image with `firewalld` and `lvm2`, built from a Dockerfile on Fedora in about five minutes, boots without relabelling.

Not verified: real hardware with `/dev/kvm`, amd64, Cilium, and the admission policy together with a VM.

## Implementation order

1. CRD, operator and `labs-sync --verify`.
2. Console in the relay, then in the frontend; grader.
3. Chart value and `make dev VM=1`.
4. Our own `centos-stream9` image with `firewalld`, and `nfsdebug11` as the first VM lab.
