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

The asset's `setup` script from the lab YAML runs once, as `/bin/sh -ec`, right after the
container starts (a Kubernetes `postStart` hook):

- The asset is not ready until the script succeeds. Any failed command stops the asset;
  the output is in the pod's events (`kubectl describe pod`).
- It runs at the same time as the entrypoint, so do not assume that a daemon is already up.
- There is no internet access: install packages in the image, not in `setup`.

## SSH between assets (optional)

`ubuntu-sshd` is the reference image. Its entrypoint generates host keys and runs sshd in the
foreground:

```sh
ssh-keygen -A -q
exec /usr/sbin/sshd -D -e "$@"
```

Users and `authorized_keys` belong in the lab's `setup` script. `useradd` leaves the account
locked, and sshd without PAM refuses even keys for it, so unlock it with
`usermod -p '*' <user>`. After changing `sshd_config`, run `kill -HUP 1`.

---

## Testing an image

Every image directory must contain a `test.sh` script. CI runs it automatically after
the Docker build; it also works locally.

### Running locally

```sh
docker build -t my-image labs/images/<image-name>
bash labs/images/<image-name>/test.sh my-image
```

### What the test script must do

The script receives the image tag as `$1` and must exit non-zero on any failure.
It should simulate a lab's `setup` script using `docker exec`:

1. Start the container (`docker run -d`)
2. Wait for the service to be ready (e.g. poll until sshd listens on `:22`)
3. Simulate user creation and key injection via `docker exec` as root
4. Verify the expected access method works (SSH, HTTP, etc.)
5. Clean up the container on exit (use a `trap cleanup EXIT`)

### Writing a test script

A minimal template for an SSH image:

```sh
#!/usr/bin/env bash
set -euo pipefail

IMAGE="${1:?usage: test.sh <image>}"
CONTAINER="lab-test-$$"
TMPDIR=$(mktemp -d)

cleanup() {
  docker rm -f "$CONTAINER" 2>/dev/null || true
  rm -rf "$TMPDIR"
}
trap cleanup EXIT

docker run -d --name "$CONTAINER" "$IMAGE"

# Wait for sshd
for i in $(seq 1 20); do
  docker exec "$CONTAINER" sh -c 'ss -tlnp | grep -q ":22 "' 2>/dev/null && break
  [ "$i" -eq 20 ] && { echo "FAIL: sshd did not start"; exit 1; }
  sleep 1
done

# Generate a throwaway keypair
ssh-keygen -t ed25519 -f "$TMPDIR/key" -N "" -q

# Simulate a setup script: create user + inject key
docker exec "$CONTAINER" sh -c "
  getent group testlab || groupadd testlab
  id testlab 2>/dev/null || useradd -m -s /bin/bash -g testlab testlab
  usermod -p '*' testlab
  mkdir -p /home/testlab/.ssh
  chown testlab:testlab /home/testlab/.ssh
  chmod 700 /home/testlab/.ssh
  touch /home/testlab/.ssh/authorized_keys
  chown testlab:testlab /home/testlab/.ssh/authorized_keys
  chmod 600 /home/testlab/.ssh/authorized_keys
"
docker cp "$TMPDIR/key.pub" "$CONTAINER:/home/testlab/.ssh/authorized_keys"
docker exec "$CONTAINER" chown testlab:testlab /home/testlab/.ssh/authorized_keys

# SSH smoke test
IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$CONTAINER")
RESULT=$(ssh \
  -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=10 \
  -i "$TMPDIR/key" "testlab@$IP" "id -un")
[ "$RESULT" = "testlab" ] || { echo "FAIL: unexpected output: $RESULT"; exit 1; }
echo "PASS"
```

Non-SSH images follow the same pattern — replace the wait loop and smoke test with
whatever access method the image provides.

### CI integration

The `integration-test` job in `.github/workflows/lab-images.yml` runs `test.sh`
for every image in the matrix. It runs after the build succeeds and blocks
`docker-push` — nothing is pushed to the registry unless the test passes.

To add a new image to CI, add its name to the matrix in the `setup` job and make
sure its directory contains a `test.sh`.

---

## Example: minimal Alpine image with SSH

```dockerfile
FROM alpine:3.21
RUN apk add --no-cache openssh-server shadow && \
    mkdir -p /run/sshd && \
    sed -i 's/#PubkeyAuthentication.*/PubkeyAuthentication yes/' /etc/ssh/sshd_config && \
    sed -i 's/#PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh
EXPOSE 22
ENTRYPOINT ["/entrypoint.sh"]
```

The `shadow` package is required on Alpine for `usermod -p` support.
