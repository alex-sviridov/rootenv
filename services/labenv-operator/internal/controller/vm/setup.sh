#!/bin/sh
# Runs the lab's setup script once, at the end of the first boot. Turning the machine off is how
# the operator learns that the script failed or did not end in ten minutes.

install -m 600 /dev/null /var/log/rootenv-setup.log
if timeout -k 10 600 sh -ex /var/lib/rootenv/setup.sh > /var/log/rootenv-setup.log 2>&1; then
  touch /var/lib/rootenv/ready
else
  echo "setup failed with status $? (124 and 137: it took too long)" >> /var/log/rootenv-setup.log
  # /dev/console may be a screen that the machine does not have. One line lists all consoles.
  # shellcheck disable=SC2013
  for tty in $(cat /sys/class/tty/console/active); do
    cat /var/log/rootenv-setup.log > "/dev/$tty"
  done
  sync
  poweroff
fi
