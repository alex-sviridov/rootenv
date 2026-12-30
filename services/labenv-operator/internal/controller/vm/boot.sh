#!/bin/sh
# Runs on every boot, before anyone can log in. LAB_USER is set by vm.go.

id "$LAB_USER" || useradd -m -s /bin/bash "$LAB_USER"

# The serial console waits for the setup script and then opens a shell.
mkdir -p /etc/systemd/system/serial-getty@.service.d
cat > /etc/systemd/system/serial-getty@.service.d/rootenv.conf <<EOF
[Service]
TimeoutStartSec=infinity
ExecStartPre=/bin/sh -c 'until [ -e /var/lib/rootenv/ready ]; do sleep 1; done'
ExecStart=
ExecStart=-/sbin/agetty --autologin $LAB_USER --noclear --keep-baud 115200 %I xterm-256color
EOF
systemctl daemon-reload
