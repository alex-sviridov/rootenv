# Labs

Lab definitions for rootenv. Everything under `definitions/` is loaded into PocketBase by `scripts/labs-sync.py` after every install and upgrade.

Validate without syncing:

```sh
python3 scripts/labs-sync.py --verify labs/definitions
```

## Directory structure

Each subdirectory under `definitions/` becomes a `folder` record; each YAML file in it (except `index.yaml`) becomes a `lab` record linked to that folder. Nesting is arbitrary.

```
labs/definitions/
  ex200/
    index.yaml       → folder metadata for "ex200"
    rhcsa1.yaml       → lab id: ex200_rhcsa1, parent: ex200
    rhcsa2.yaml       → lab id: ex200_rhcsa2, parent: ex200
  networking/
    advanced/
      bgp.yaml        → lab id: networking_advanced_bgp, parent: networking_advanced
```

- **Lab id** = the underscore-joined path from `definitions/`, without the `.yaml` extension.
- **`index.yaml`** — optional per folder. Keys: `meta.title`, `meta.description`. If absent, the folder's title defaults to the directory name. Not synced as its own record.
- IDs must be unique — enforced by path uniqueness, since two files can't share a path.

## Lab YAML schema

```yaml
meta:
  title: Human-readable lab name       # required
  description: Short description        # optional

content:                                # required, non-empty list; order = sidebar order
  - title: Task Title                   # required
    content: |                          # required — markdown body, may include ```exercise blocks (see below)
      Markdown body.

finalCheck:                             # optional, see "Final check" below

environment:
  duration: 90                          # minutes; how long an attempt's VMs live before auto-decommission
  assets:                               # required, non-empty list
    - name: server-0                    # required, unique within the lab
      type: container                   # optional — container (default) or vm, see below
      image: ubuntu                     # required — container image name
      cpu: 100m                         # required
      memory: 128Mi                     # required
      disk: 5Gi                         # required
      protocols:                        # required — exec for a container; ssh, console for a vm
        - exec
      setup: |                          # optional — shell script run once at provision time
        useradd -m -s /bin/bash lab
```

Rules:
- `meta`, `content` and `finalCheck.content` are shown to users; `environment` is never exposed to the frontend (see `labs_userview` in the backend).
- Task order in `content` is the sidebar order.
- Each entry in `environment.assets` becomes one `servers` record per attempt; the asset's `name` is what the frontend/relay uses to address that server (e.g. in `/relay/exec/<attemptID>/<assetName>/`).
- `setup` is a shell script executed once, as root, right after the asset's container starts — use it for anything that needs to exist before the student's first command (users, keys, seeded files). It runs with `sh -e`: any failed command stops the asset, and `kubectl logs` shows which one. The terminal opens as root, so the student's own files belong in `/root`.

## Virtual machines

Use `type: vm` when a lab needs a real system: systemd, SELinux, firewalld, LVM, kernel modules or a reboot. For everything else a container starts faster and costs less. A lab may mix both.

```yaml
    - name: server-0
      type: vm
      image: centos-stream9             # a disk from vm-images/, or a public containerDisk
      cpu: "1"                          # the machine sees it rounded up to whole cores
      memory: 1536Mi                    # memory of the machine; it needs about 1 GB to boot
      disk: 5Gi                         # how much it may write; the size it sees comes from the image
      extraDisks: [2Gi, 2Gi]            # optional, up to 4 empty disks: /dev/vdb, /dev/vdc, ...
      user: student                     # optional, root by default; who the terminals log in as
      protocols:
        - ssh
        - console
```

- The student watches the machine boot. The prompt appears when `setup` has succeeded, so long scripts are felt as a slow boot. After ten minutes the script counts as failed.
- `user` is created before `setup` runs if the image does not have it. `setup` runs as root and may add rights: `echo "student ALL=(ALL) NOPASSWD: ALL" > /etc/sudoers.d/student`.
- A student who is root can read `setup` inside the machine. Do not put answers there.
- `ssh` is a normal terminal: it fills the window, and every click opens another one. It waits until the machine is ready, also after a reboot. It needs a running sshd and port 22, so always offer `console` too.
- `console` is a serial line: 80×24, one window per machine. The page calls it `tty`.
- `extraDisks` come without partitions or file systems and keep their content after a reboot. Their full size counts towards `labs.quota`, so keep them small: 1–2 GiB is enough for LVM. The small read-only disk after them belongs to cloud-init.
- A mistake in `/etc/fstab` can keep the machine from booting, and the student has to start again. Ask for `findmnt --verify` and `mount -a` before a reboot. If the lab is about such a failure, give root a password in `setup`: then `console` lets the student into emergency mode, see `ex342/bootfail.yaml`.
- One lab may use 2 CPUs and 4 GiB of memory in total by default (`labs.maxCPU`, `labs.maxMemory` of the chart).
- `setup` runs with `sh -ex`, and root can read its log. Begin it with `set +x` if it creates a secret.
- `make labs-test` skips labs with virtual machines, because it runs in Docker. Start them with `make dev VM=1`.

## Exercises (auto-grading)

Any task's `content` markdown can embed exercises as fenced code blocks with the info-string `exercise`:

````markdown
```exercise
description: Create /tmp/labfile owned by bob
type: term
asset: server-0
template:
chown\s+bob\s+/tmp/labfile
```
````

- **`description`** — required, shown to the student as the exercise's label.
- **`type`** — required: `term` searches the terminal's output, `check` runs a script in the server, see below.
- **`asset`** — optional. If present, must match a `name` in this lab's `environment.assets[]`; the exercise is graded only against that asset's terminal output. Omitted means lab-wide — satisfied if the pattern shows up on *any* asset.
- **`template`** — required, always the last field. **For `term` this is a regular expression matched against the student's terminal output, not a shell command** — it's satisfied once the pattern appears anywhere in that asset's recent scrollback. Everything from the `template:` line to the closing fence is the pattern body verbatim, so multi-line regexes are fine without YAML block-scalar syntax. Field order otherwise doesn't matter.

**`type: check`** passes when its script succeeds. Prefer it to `term` when the result matters and not the command:

````markdown
```exercise
description: Create /tmp/labfile owned by bob:wheel
type: check
asset: server-0
path: /tmp/labfile
template:
[ "$(stat -c %U:%G /tmp/labfile)" = bob:wheel ]
```
````

- `asset` is required. A virtual machine must offer the protocol `ssh`, and its checks stop while sshd or port 22 is closed.
- `path` is optional: an absolute path. The script runs about a second after this file changes, but not more often than every five seconds. For a directory only added, removed and renamed files count, not changes inside them.
- Without `path` the script runs every five seconds. Give a `path` whenever there is one, the student gets the answer sooner: `/etc/passwd` for a new user, `/etc/fstab` for a mount, the pid file of a service.
- Scripts of a server run one after another, so keep them quick.
- The script runs with `sh` and has ten seconds. In a container it runs as the user of the image, normally root, in a virtual machine always as root. It must not change the server. To check as another user: `su bob -c 'test -r /srv/report'`.
- It must fail before the student has done the task: it also runs once after `setup`.

A task may have zero, one, or several exercise blocks. `labs-sync.py` numbers each one `"<task#>.<exercise#>"` (1-indexed, exercise number resets per task), validates any `asset` reference against `environment.assets`, and — only at sync time, for storage — rewrites each block down to just `id` and `description` before it reaches PocketBase, so `type`/`asset`/`path`/`template` never reach the frontend.

See [`docs/lab-grade.md`](../docs/lab-grade.md) for how exercises get graded end to end, from sync through to the live regex matching against a student's terminal.

## Final check

Exercises pass while the student works, and stay passed. A final check looks at the servers once, at the end, and tells whether everything works together. It is the last item in the list of tasks:

```yaml
finalCheck:
  content: |                            # optional — markdown shown above the button
    Before you finish, reboot **server-0** and see that the site still works.
  checks:                               # required, non-empty list
    - description: The site is served from /srv/web     # required, plain text
      scripts:                          # required, non-empty list; all must succeed
        - asset: server-0
          script: findmnt -M /srv/web && systemctl is-active httpd
        - asset: client
          script: curl -fs http://server-0/
```

The student presses "Finish and check" and confirms. All terminals of the lab are closed and cannot be opened again, then every check becomes "Passed", "Failed" or "The server does not respond". There is no way back into the lab: to try again, the student starts a new one. The servers stay until "Decommission" or the end of `duration`.

- Before the button is pressed, the student sees `content` but not the descriptions: they may be hints. Say in `content` what the student needs to know.
- Scripts run like those of `check` exercises: with `sh`, in a container as the user of the image, in a virtual machine as root, which must offer `ssh`. They have 30 seconds each.
- Only the exit code of the whole script counts. Join conditions with `&&`: in a script of several lines the result of all but the last command is lost.
- A server that is rebooting gets up to five minutes to come back, then its checks become "The server does not respond".
- What the student started in the background keeps running. A script that needs a service to survive a reboot can check `systemctl is-enabled`, or `content` can ask for a reboot.
- A student who is root can fake any result, so this is a tool for learning and not an exam.
- The key is spelled `finalCheck`. A misspelled key at the top level is ignored without an error.

In a walkthrough, `lab.final_check()` returns the descriptions of the checks that failed, see `labs/tests/ex200/test_rhcsa1.py`. A final check that passes without any work fails the tests.

## Testing labs

```sh
pip install -r labs/tests/requirements.txt
make labs-test        # needs Docker
```

The tests are pytest with [testinfra](https://testinfra.readthedocs.io). They start a lab's servers in Docker the way labenv-operator starts them in Kubernetes: the image's own command, short host names, `setup`, no internet.

- **Every lab** is started automatically; a failing `setup` or a server that exits fails the test.
- **A walkthrough** proves that the lab can be completed. Put it in `labs/tests/<folder>/test_<lab>.py`, one test per task, with the same commands as in the lab's text:

```python
LAB = "ex200/rhcsa1"

def test_2_change_owner(lab):
    with lab.task(2):                               # exercises 2.* must pass here, not earlier
        lab["server-0"].type("chown bob:wheel /tmp/labfile")
    assert lab["server-0"].host.file("/tmp/labfile").user == "bob"
```

`type` runs commands like a student and matches the output against the lab's exercises; scripts of `check` exercises run after it. `host` is a testinfra host for checking the real state of the server. Tests of one file share the servers and run in order. See `labs/tests/deeplinux/test_deepssh.py`.

## Images

`vm-images/` holds the disks of virtual machines, see its [README](vm-images/README.md). `images/` holds Dockerfiles for the container images labs reference by name in `environment.assets[].image` (see [`infra.md`](../docs/infra.md) for how these get built).
