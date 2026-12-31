# ADR 0007: Final check of a lab

- **Status:** accepted, implemented except for the web page
- **Date:** 2026-12-31

## Context

Exercises pass while the student works, and stay passed. They do not tell whether everything still works together at the end. A lab may now have a final check: the student ends the work, and the servers are checked once as they are.

## Decision

A lab may define `finalCheck`. The page shows it as the last item of the task list.

```yaml
finalCheck:
  content: |                 # optional markdown above the button
    Reboot the server before you finish.
  checks:                    # at least one
    - description: lv_web is mounted at /srv/web
      scripts:               # all of them must succeed
        - asset: server-0
          script: findmnt -M /srv/web
```

- **Finishing is final.** All terminals close and no new ones open. To try again, the student starts a new attempt.
- The descriptions appear only after finishing, because they may be hints. Before that no API returns them.
- The servers stay until the student decommissions the lab or its time runs out.
- The result is stored in the attempt with its descriptions, so it outlives the lab and later changes of the YAML.
- The student sees a status for each check, never the output of a script.

### How it runs

```
button ──► PocketBase: desired_state = finished
       ──► attempt-controller: LabEnvironment spec.finished = true
             ├──► every relay-exec: closes the terminals of the attempt
             └──► relay-grader ──► relay-exec runs the scripts
                       └──► status.finalCheck ──► attempt-controller ──► attempts.final_check
```

relay-grader runs the check because there is only one, and it already writes to the status. It watches `LabEnvironment` objects, so the check also runs when the page is closed. Exercises are no longer graded after finishing.

### Access

- When an attempt is created, the hook sets `final_check` itself: `open` if the lab has a final check, otherwise empty. A user can send any field when creating an attempt, so without this they could store a passed result.
- A user may change `desired_state` only from `provisioned` to `finished`, and from either to `decommissioned`. Finishing needs a running lab and `final_check` in state `open`.
- `spec.finished` cannot go back to false; the CRD enforces it.
- relay-exec refuses a new terminal when PocketBase says that the attempt is finished. It closes open ones when its watch reports `spec.finished`. A new session is registered first and compared with the watch afterwards, so none slips through in between.
- relay-exec takes the scripts from the `LabEnvironment` and runs them only when `spec.finished` is set. relay-grader names only the attempt and the script.
- The result of a script is its exit status, reported by Kubernetes or SSH. Its output is discarded, because the student may be root and print anything.

### Failures

- **Only an exit status decides.** If the connection is lost or a machine is booting, relay-grader tries again. Five minutes after the start a server without an answer counts as not passed, with the state `unreachable`. A server that has stopped gets it at once. Every script is tried at least once, also after the five minutes. The start time is in the status, so a restart of relay-grader does not extend it.
- A script has 30 seconds. `timeout` in the server enforces it, and so does relay-exec, because the student can replace `timeout`.
- Servers are checked at the same time, the scripts of one server one after another. relay-grader limits how many run in total, so many students finishing together do not overload it.
- After a restart relay-grader continues: checks with a result keep it, the scripts of the others run again. A script must therefore not change the server, as for `check` exercises.
- For a finished attempt attempt-controller patches the `LabEnvironment` and never applies it. Applying would create an expired lab again. If the lab is gone, the attempt becomes `decommissioned`.
- attempt-controller also copies the result when a `LabEnvironment` is deleted. Otherwise a result that PocketBase missed during an outage would be lost.
- If the lab disappears during the check, the page shows the check as interrupted.
- `ListActiveAttempts` must read all pages. Finished attempts stay in its list, and PocketBase returns only 30 records by default, so other attempts could be left out.

## Alternatives

- **Repeating the final check.** It needs terminals that open again and several results. Exercises already give repeated feedback.
- **relay-grader tells every relay-exec to close terminals.** It would know when they are closed, but would have to find all replicas, including those that are shutting down and still have terminals.
- **Killing the student's processes.** They cannot be told apart from services that the lab asks for.

## Consequences

- relay-exec and relay-grader need `list` and `watch` on `labenvironments`. They ask only for finished ones, which needs the new CRD: apply it before updating the services.
- relay-grader waits three seconds before the check. This is not a guarantee: a relay-exec that has lost its watch closes terminals later.
- Processes that the student left in the background keep running during the check.
- A student who is root can fake the result, for example by replacing `findmnt`, and a background process can read the scripts. The result is feedback for the student, not proof for a certificate. An ordinary user of a virtual machine without sudo cannot do that.
