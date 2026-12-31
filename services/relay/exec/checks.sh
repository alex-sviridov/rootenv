#!/bin/sh
# Runs inside a lab server. checks.go adds the function "checks", which calls check for every
# exercise, and starts watch.

# watch PATH... looks at all files once a second. One stat for all of them keeps this cheap.
watch() {
  tick=0
  while :; do
    sleep 1
    tick=$((tick + 1))
    files="
$(stat -L -c '%n|%i %z' "$@" 2> /dev/null)"
    checks
  done
}

# stamp PATH sets $stamp to the inode and the change time of a file, or to "missing". Editors
# replace files, and the change time also covers the owner and the mode.
stamp() {
  stamp=missing
  case $files in *"
$1|"*)
    stamp=${files#*"
$1|"}
    stamp=${stamp%%"
"*}
  esac
}

# check NUMBER ID PATH SCRIPT prints ID once SCRIPT succeeds. It runs when PATH has changed, or
# always without PATH. Five seconds pass before every run, also before the first one, or reloading
# the page would run the script more often.
check() {
  next=5 seen=
  eval "next=\${next_$1:-5} seen=\${seen_$1:-}"
  [ "$tick" -ge "$next" ] || return 0
  stamp "$3"
  if [ -n "$3" ] && [ "$stamp" = "$seen" ]; then
    return 0
  fi
  next=$((tick + 5))
  # In the environment, unlike in the arguments, other users cannot read the script.
  # shellcheck disable=SC2016 # The inner shell expands $CHECK.
  if CHECK=$4 timeout -k 1 10 sh -c 'eval "$CHECK"' > /dev/null 2>&1; then
    echo "$2"
    next=999999999
  fi
  eval "next_$1=\$next seen_$1=\$stamp"
}
