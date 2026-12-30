#!/bin/sh
# Runs inside a lab server. checks.go adds one watch per exercise and waits for relay-exec to
# disconnect.

# watch ID PATH SCRIPT prints ID once SCRIPT succeeds. It tries when PATH changes, or every five
# seconds without PATH. Editors replace files and a file may not exist yet, so it compares the
# inode and the change time, which also covers the owner and the mode.
watch() {
  seen=
  while :; do
    now=$(stat -L -c '%i %z' "$2" 2>&1)
    if [ -z "$2" ] || [ "$now" != "$seen" ]; then
      seen=$now
      # In the environment, unlike in the arguments, other users cannot read the script.
      if CHECK=$3 timeout -k 1 10 sh -c 'eval "$CHECK"' > /dev/null 2>&1; then
        echo "$1"
        return
      fi
    fi
    if [ -n "$2" ]; then sleep 1; else sleep 5; fi
  done
}
