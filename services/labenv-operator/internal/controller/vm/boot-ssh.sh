#!/bin/sh
# Runs after boot.sh in machines that offer SSH. Lets relay-exec log in as LAB_USER for the
# terminal and as root for checks, and nobody else. LAB_USER, MACHINE and SSH_KEY are set by vm.go.
#
# The key is not in the home directory, where the user may delete it. A login ends with status 75,
# which relay-exec knows as "try again", until the setup script has succeeded, and if relay-exec is
# looking for another machine: the key is the same everywhere, and addresses are used again.
# Refusing the key instead would make sshd block relay-exec for too many failures.

mkdir -p /etc/ssh/rootenv /etc/ssh/sshd_config.d
cat > /etc/ssh/rootenv-login <<EOF
[ -e /var/lib/rootenv/ready ] || exit 75
case \$SSH_ORIGINAL_COMMAND in
  $MACHINE) exec "\$SHELL" -l ;;
  "$MACHINE check") exec /bin/sh ;; # the script comes through stdin
  *) exit 75 ;;
esac
EOF
for user in root "$LAB_USER"; do
  echo "restrict,pty,command=\"exec /bin/sh /etc/ssh/rootenv-login\" $SSH_KEY" > "/etc/ssh/rootenv/$user"
done
echo 'AuthorizedKeysFile .ssh/authorized_keys /etc/ssh/rootenv/%u' > /etc/ssh/sshd_config.d/00-rootenv.conf
