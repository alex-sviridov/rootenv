# ADR 0006: Extra disks of virtual machines

- **Status:** accepted, implemented
- **Date:** 2026-12-31

## Context

Labs about LVM, partitions or file systems need disks that the student may erase. A virtual machine of [ADR 0003](0003-virtual-machines-with-kubevirt.md) has only its system disk.

## Decision

A VM may have up to four extra disks. A lab gives only their sizes:

```yaml
- name: server-0
  type: vm
  disk: 5Gi
  extraDisks: [2Gi, 2Gi]   # /dev/vdb and /dev/vdc
```

- They are `emptyDisk` volumes of KubeVirt: sparse files in the pod of the machine. They survive a reboot and disappear with the lab.
- They come empty. A lab that needs them prepared does it in `setup`.
- They are attached between the system disk and the cloud-init disk, so they are always `/dev/vdb`, `/dev/vdc` and so on.
- Their serial numbers are `extra-1`, `extra-2`. LVM of RHEL 9 remembers disks by serial number, and without one by the device name, which is less reliable.
- The cloud-init disk is read-only in every VM. Next to empty disks it looks like one more to practice on.

### Capacity

KubeVirt does not count `emptyDisk` in the limits of the pod. The operator adds the sizes to the `ephemeral-storage` limit; otherwise a student who fills the disks would lose the lab. The quota of the namespace therefore counts the full size, although the files grow only when written to.

## Alternatives

- **PVCs.** They need a storage class and somebody to delete them, for disks that live as long as the lab.
- **Loop devices in `setup`.** They work without a change, but do not come back after a reboot and do not look like disks.
- **A list of objects with name and size.** Nothing but the size is needed today.

## Consequences

- A mistake in `/etc/fstab` can stop the boot in emergency mode, where neither terminal lets the student in, unless `setup` has given root a password for the console. Labs should ask for `findmnt --verify` and `mount -a` before a reboot.
- `centos-stream9` has `lvm2`, `parted` and `gdisk`, but not `mdadm`, `cryptsetup`, `vdo` or `stratisd`. Labs about those need a new version of the image. `almalinux10` has `lvm2` and `cryptsetup`.
