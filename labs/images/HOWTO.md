# Lab Image Requirements

This document describes the minimal contract a container image must satisfy to be used
as a lab asset in rootenv.

## Required

1. **Long-running process as PID 1.** labenv-operator runs the image's own `ENTRYPOINT` and
   `CMD`, and a lab pod is never restarted. Run whatever the lab needs (sshd, a custom
   daemon) in the foreground. A shell also works, because stdin is kept open: this is why
   plain `ubuntu` can be used.
2. **Root as the container user.** Both the `setup` script and the student's terminal run as
   the image's default user. Root in the container is an unprivileged user on the node.
3. **`/bin/sh`.** It runs the `setup` script and the terminal.

## How `setup` runs

The asset's `setup` script from the lab YAML runs once, with `sh -e`, right after the
container starts (a Kubernetes `postStart` hook):

- The asset is not ready until the script succeeds. Any failed command stops the asset;
  the commands and their output are in the pod's log (`kubectl logs`).
- It runs at the same time as the entrypoint, so do not assume that a daemon is already up.
- There is no internet access: install packages in the image, not in `setup`.

## SSH between assets (optional)

`ubuntu-sshd` is the reference image. Its PID 1 is BusyBox `init`, which reads `inittab` and
restarts sshd whenever it exits. A student can therefore break `sshd_config` without losing
the server. sshd writes its log to `/var/log/auth.log`.

Users and `authorized_keys` belong in the lab's `setup` script. `useradd` leaves the account
locked, and sshd without PAM refuses even keys for it, so unlock it with
`usermod -p '*' <user>`.

## Testing an image

Images are tested together with labs, see [Testing labs](../README.md#testing-labs). Tests of the
image itself go to `labs/tests/test_<image>.py`. To publish a new image from CI, add its name
to the matrix in `.github/workflows/lab-images.yml`.
