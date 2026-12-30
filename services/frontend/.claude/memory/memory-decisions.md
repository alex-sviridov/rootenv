---
description: Key architectural and implementation decisions made for the frontend module
paths:
  - "frontend/*"
---

# Frontend Decisions

## Shared pb instance via `src/lib/pb.js`
Extracted PocketBase instantiation into a shared module so auth state is visible across all API modules. Rejected: each module owning its own instance (breaks auth token sharing).

## `withLoading` as a private store helper
Duplicated once per store rather than extracted to a shared utility. Keeps stores self-contained; two occurrences don't justify an abstraction.

## Validation in stores, not API modules
Client-side input validation (required fields, email format, password min length, confirmation match) lives in store actions — they are the user-input boundary. API modules stay pure.

## `signUp` auto-logs in
`signUp` calls `register` then `login` in sequence and sets `user` directly. Rejected: register-only (worse UX, forces a separate login step).

## Signing out is a full page load
`App.vue` goes to `/login` with `location.assign` when the user is gone, also from another tab. Resetting every store, socket and subscription by hand is easy to get wrong: it used to leak the previous user's lab and terminal.

## LabConsole tab state ownership
Tab state (`tabs`, `activeTabId`) lives in LabView, not LabConsole. LabConsole is a pure display component — it receives tabs as props and emits `select-tab`/`close-tab` back up. This lets LabView control which tabs exist as servers are decommissioned.

## TerminalPanel uses v-show, not v-if
All tab panels are mounted once and toggled with `v-show` so the WebSocket connection stays alive when switching tabs. `v-if` would teardown/recreate the WS on every switch.

## Relay WebSocket URL and auth
`openRelay()` in `src/lib/relay.js` uses `location.host`, so it works behind any proxy, and sends the token in the `pb_auth` cookie. The first message is NOT a token: relay-exec would type it into the shell.

## xterm.js integration
`@xterm/xterm` + `@xterm/addon-fit` for terminal rendering. Status messages (connecting, errors, disconnection) are written to the terminal buffer itself via `terminal.writeln()` — not HTML overlays — so they render like real terminal output. WebSocket binary frames are passed as `Uint8Array` to `terminal.write()`. `FitAddon` resizes the terminal to fill its container; `ResizeObserver` on the terminal DOM element ensures fit updates when the sidebar/panels resize. `cursorBlink: true`, `cursorStyle: 'block'`, `fontSize: 12` with Tailwind slate theme.

## Ports
Production (nginx-unprivileged) listens on 8080. The development server (Vite in k3d, HTTPS) listens on 8443.

## Security headers live in `nginx.conf`
The CSP does not apply in `make dev`. After adding a dependency that loads scripts, styles or images, check the production image.

## UI preferences stay in localStorage
The `users` collection has no settings field, and PocketBase ignores unknown fields without an error.

## Production Dockerfile: nginxinc/nginx-unprivileged + explicit USER
`Dockerfile` uses `nginxinc/nginx-unprivileged:alpine` (runs as uid 101 by default). `USER nginx` must be declared explicitly even though the image already sets it — static scanners (Trivy/Hadolint DS-0002) check for the instruction in the file, not the runtime user.

## Test mocking strategy
API tests mock `@/lib/pb` directly. Store tests mock `@/api/*`. Using `vi.hoisted()` for mock variables referenced inside `vi.mock()` factories.
