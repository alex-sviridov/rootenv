#!/bin/sh
# Runs after boot.sh in machines that offer SSH. Lets relay-exec log in as LAB_USER, and nobody
# else. LAB_USER, MACHINE and SSH_KEY are set by vm.go.
#
# The key is not in the home directory, where the user may delete it. A login ends with status 75,
# which relay-exec knows as "try again", until the setup script has succeeded, and if relay-exec is
# looking for another machine: the key is the same everywhere, and addresses are used again.
# Refusing the key instead would make sshd block relay-exec for too many failures.

mkdir -p /etc/ssh/rootenv /etc/ssh/sshd_config.d
cat > "/etc/ssh/rootenv/$LAB_USER" <<EOF
restrict,pty,command="[ \"\$SSH_ORIGINAL_COMMAND\" = $MACHINE ] && [ -e /var/lib/rootenv/ready ] || exit 75; exec \$SHELL -l" $SSH_KEY
EOF
echo 'AuthorizedKeysFile .ssh/authorized_keys /etc/ssh/rootenv/%u' > /etc/ssh/sshd_config.d/00-rootenv.conf
