# Frontend

**Stack:** Vue.js, PocketBase JS SDK, xterm.js, tailwind.css

## UI Structure
Lab view has three panels:
- **Sidebar**: task list, lab controls (provision/decommission), state of each server
- **Content**: markdown render of selected task
- **Console**: tabbed; each tab is a separate shell in a lab pod, through relay-exec

## Auth
PocketBase SDK (email/password). Signing out reloads the page, which closes terminals and clears all state.

## Relay Connection
Open every relay WebSocket with `openRelay()` from `src/lib/relay.js`: it puts the token in a cookie. Never send the token as a message, relay-exec types messages into the shell.

## Lab Browsing
Labs grouped by directory — UI mirrors `labs/` structure (subdirectory = group).

## Component Structure
- One responsibility per component; small and readable
- Shared components → `components/ui/`; view-specific → `components/<viewname>/`

## State & API
- Pinia stores and API modules are strictly separate — stores don't fetch, API modules don't import stores

## Styling
- Tailwind utility classes only; custom CSS only when Tailwind can't express it

## Testing Policy
- Unit tests mock the server and the router. Check user journeys in `e2e/` (`make e2e`)
- Write test first, then implement; feature is not done until test passes

## Memory Maintenance
At the start of any frontend work, read `services/frontend/.claude/memory/MEMORY.md`.
Write immediately when a decision, invariant, or preference is discovered — not at session end:
- Architecture invariant → `services/frontend/.claude/memory/memory-architecture.md`
- Implementation decision → `services/frontend/.claude/memory/memory-decisions.md`
- Coding style or workflow preference → `services/frontend/.claude/memory/memory-preferences.md`
Only write to this module's memory. Cross-module concerns (e.g. relay WebSocket interface, PocketBase collections) go to `.claude/memory/`.
Before implementing any relay connection, read `.claude/memory/memory-relay-interface.md`.

## Dockerfiles
- `Dockerfile` — production; multi-stage, `nginxinc/nginx-unprivileged:alpine`, port 8080, `USER nginx` required for DS-0002
- `Dockerfile.dev` — Vite over HTTPS on port 8443 with `vite.dev.config.js`, used by `make dev`
