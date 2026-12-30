#!/bin/sh
# Runs the lab's setup script once, at the end of the first boot. Turning the machine off is how
# the operator learns that the script failed.

install -m 600 /dev/null /var/log/rootenv-setup.log
if sh -ex /var/lib/rootenv/setup.sh > /var/log/rootenv-setup.log 2>&1; then
  touch /var/lib/rootenv/ready
else
  # /dev/console may be a screen that the machine does not have.
  # shellcheck disable=SC2013 # one line lists them all
  for tty in $(cat /sys/class/tty/console/active); do
    cat /var/log/rootenv-setup.log > "/dev/$tty"
  done
  sync
  poweroff
fi
