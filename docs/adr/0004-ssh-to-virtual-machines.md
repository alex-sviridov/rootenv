# ADR 0004: SSH to virtual machines

- **Status:** accepted, implemented
- **Date:** 2026-12-30

## Context

[ADR 0003](0003-virtual-machines-with-kubevirt.md) gives virtual machines a serial console only. It is always 80×24 and allows one window per machine. Its shell always belongs to root, while some labs are about an ordinary user.

## Decision

A VM may offer the protocol `ssh` next to `console`. relay-exec logs in over SSH and connects the browser to a terminal, like it does with `exec` in a container: the size follows the window, and every tab is a shell of its own.

```yaml
- name: server-0
  type: vm
  user: student            # root by default
  protocols: [ssh, console]
```

- The user is created before `setup` if the image does not have it. Rights such as sudo are up to `setup`.
- `console` logs in as the same user. Otherwise it would be a way around `user`.
- Offer `console` too. It is the way in when the student stops sshd or closes port 22, and it shows the boot.

### Connection

- relay-exec connects to port 22 of the machine directly, by the DNS name from the attempt's Service. A NetworkPolicy of the chart allows this to relay-exec only.
- The user comes from the `LabEnvironment`, never from the URL. This also tells whether the lab offers SSH at all. relay-exec needs `get` on `labenvironments` for it.
- The relay keeps trying while the machine boots, runs `setup` or reboots, up to 15 minutes or until the lab is gone. Input is dropped meanwhile. Leaving the shell ends the session.

### Key

- There is one Ed25519 key per installation. The chart creates it like the passwords. relay-exec logs in with it, the operator derives the public part, and only that part gets into a machine.
- The public key is in `/etc/ssh/rootenv/<user>`, outside the home directory. It allows a terminal and, for the checks of [ADR 0005](0005-exercises-that-check-the-server.md), a script as root, and nothing else.
- Every machine accepts the same key, so the relay also names the machine it wants, `a-<attempt>-<asset>`, and a machine with another name refuses. Without this, a terminal that reconnects could end up in the lab of another user: DNS answers are cached, and addresses are used again.
- The relay does not check host keys: a machine creates its own at boot. What remains is a student who replaces sshd in their own machine and then gets the address of a deleted one. They could show a false terminal to its owner, but never get into another machine.

### Setup

A login before `setup` has succeeded is accepted but ends at once with status 75, and the relay tries again. Installing the key only after `setup` would be simpler, but OpenSSH 9.8 and newer blocks an address after several refused logins.

## Alternatives

- **Port forwarding through KubeVirt.** virt-api connects to the pod's address itself, so the NetworkPolicy would have to be opened anyway, for a component that is not ours. relay-exec would also get the right to reach every port.
- **SSH certificates or a key per attempt.** They limit what a stolen key can do. But relay-exec can already enter every lab, and certificates depend on the clock of the machine.
- **The user in the URL.** Students could choose who they are.

## Consequences

- A stolen key is useful only together with network access as relay-exec.
- Changing the key locks relay-exec out of running machines. Their consoles still work.
- A student who edits `/etc/ssh` as root can break `ssh` for their own lab.
