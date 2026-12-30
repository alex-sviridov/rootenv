# Disks of virtual machines

Each folder builds one disk for assets with `type: vm`. A disk is a container image with one file in `/disk` ([containerDisk](https://kubevirt.io/user-guide/storage/disks_and_volumes/#containerdisk)).

**What a disk needs:** systemd, cloud-init and a serial console with a login prompt. Public cloud images have all three. Labs have no internet access, so install packages here, not in the lab's `setup`.

## Changing a disk

Nodes keep a disk after the first download, more than 1 GB. That is why disks are not published with every release, but have their own version:

1. Change the `Dockerfile`.
2. Raise the version in `labs.images` of [`deploy/chart/values.yaml`](../../deploy/chart/values.yaml).

The workflow `vm-images.yml` builds the disk in the pull request. The next release publishes it if this version does not exist yet.

A new disk also goes into `labs.images` and into the `vm` profile of `skaffold.yaml`. `vm-images.yml` builds only the disk in `NAME`, so a second one needs a matrix there.
