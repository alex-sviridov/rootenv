---
description: Key decisions made about lab format, structure, or authoring conventions
paths:
  - "labs/*"
---

# Labs Decisions

_Record decisions here as they are made — include what was decided, why, and what alternatives were rejected._

## `platform`/`ssh_user` asset fields removed (2026-07-06)

Every lab YAML's `environment.assets[]` entries carried `platform: container` and (inconsistently) `ssh_user: lab`, but neither field was ever read by `labs-sync.py`, `attempt-controller`'s `Asset` struct, the `LabEnvironment` CRD, or `labenv-operator` — confirmed via repo-wide grep before removal. They were write-only authoring metadata from an earlier design. Removed from all 4 lab files that had them (`ex200/rhcsa1.yaml`, `ex200/rhcsa2.yaml`, `ex342/nfsdebug11.yaml`, `deeplinux/deepssh.yaml`); `labs-sync.py --verify` still passes 8/8 after removal. Do not reintroduce without first wiring a consumer.

## Assets run the image's own command; `setup` is a postStart hook (2026-12-29)

labenv-operator used to override every image with `sleep infinity` and ignore `setup`. It now keeps the image's command and runs `setup` as a Kubernetes `postStart` hook with `sh -exc`. Rejected: running `setup` through `pods/exec` from the operator, because only relay-exec may exec into lab pods. The `lab` user never existed after `ssh_user` was removed, and the terminal opens as root, so `deepssh.yaml` now puts the student's keys in `/root/.ssh`.

## sshd runs under BusyBox init; labs are tested with pytest + testinfra (2026-12-29)

- `ubuntu-sshd` uses `busybox init` (`inittab`, `respawn`) as PID 1, so a broken `sshd_config` does not kill the server. tini and dumb-init do not restart processes; s6, runit and supervisord need more files or Python.
- `deepssh.yaml`: `check:` blocks became `term` exercises. All copying goes through workstation, because ca-host must not have access to the servers. admin logs in as root, engineer as `engineer`: sshd `Match` cannot test certificate principals.
- A `script` exercise type (running a check inside the server) was proposed; the user chose not to add it. State-based grading will be done later through inotify.

## Virtual machines (2026-12-30, ADR 0003)

- Disks have their own version in `labs.images` of the chart: publishing them with every release would make nodes download more than 1 GB again.
- The build stage must be Fedora. On Debian virt-customize cannot set SELinux labels, so every machine relabels at boot.
- The CentOS cloud image has nfs-utils but no firewalld or lvm2.

## EX342 labs (2026-12-31)

Six teaching labs, one topic each, replaced `nfsdebug11` and `servicefail`. Learned while testing them on AlmaLinux 10:

- LVM ignores `global_filter` while the devices file is in use, the default since RHEL 9. `lvmrepair` sets `use_devicesfile = 0`.
- `authselect check` looks at the links in `/etc/pam.d`, not at the content of the files. `faillock` breaks the links.
- OpenSSH blocks an address after several wrong passwords, so `faillock` exempts localhost from `PerSourcePenalties`.
- Emergency mode asks for root's password on the serial console, and the image has none: `bootfail` sets one.
