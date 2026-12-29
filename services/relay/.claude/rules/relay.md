# Relay

**Stack:** Go. Two binaries, `relay-exec` and `relay-grader`, share `pkg/relaybase` and `pkg/pbclient`. Behavior, protocol and configuration are described in `services/relay/README.md`; keep it current.

## Constraints
- Both services are shared by all attempts. A mistake in access checks exposes every lab, so never add a switch that disables them.
- Attempt and asset names from the URL go into pod names and API paths. They must pass the patterns in `relaybase/handler.go` first.
- A terminal must never wait for relay-grader.
- One attempt must not affect another: bound every buffer, and never hold a lock shared by attempts during I/O.
- relay-exec is stateless and runs in several replicas; relay-grader runs as one.

## Memory Maintenance
At the start of any relay work, read `services/relay/.claude/memory/MEMORY.md`.
Write immediately when a decision, invariant, or preference is discovered — not at session end:
- Architecture invariant → `services/relay/.claude/memory/memory-architecture.md`
- Implementation decision → `services/relay/.claude/memory/memory-decisions.md`
- Coding style or workflow preference → `services/relay/.claude/memory/memory-preferences.md`
Only write to this module's memory. Cross-module concerns go to `.claude/memory/`.
When the WebSocket interface changes (URL, auth, protocol, error behavior), also update `.claude/memory/memory-relay-interface.md` — the frontend depends on it.
