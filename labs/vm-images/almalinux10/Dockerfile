# Disk of a virtual machine. How to change and publish it: labs/vm-images/README.md
FROM quay.io/containerdisks/almalinux@sha256:8a64f45293b694974eaa49591a9474057b236b0e4a2e9faaaed75fc2df80c290 AS base

# On Debian virt-customize cannot set SELinux labels, and every machine would do it at boot.
FROM quay.io/fedora/fedora:43@sha256:540a478fc25d266a6c63f13050b6dfd6232e9937c8af9025e7eb3c4e6e7d8a51 AS build
# passt does not work inside a build. Without it the network of QEMU is used.
RUN dnf -qy install --setopt=install_weak_deps=False guestfs-tools && rm -f /usr/bin/passt*
COPY --from=base /disk/ /disk/
# force_tcg: a build has no access to /dev/kvm
RUN LIBGUESTFS_BACKEND=direct LIBGUESTFS_BACKEND_SETTINGS=force_tcg virt-customize \
    --add /disk/disk.img \
    --install bash-completion,cryptsetup,gcc,httpd,lvm2,policycoreutils-python-utils,vim-enhanced \
    --run-command 'dnf clean all' \
    --truncate /etc/machine-id \
    --selinux-relabel

FROM scratch
COPY --from=build --chown=107:107 /disk/ /disk/
USER 107
