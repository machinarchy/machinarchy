# ADR-105: The web UI is a React and TypeScript app, built by Vite and embedded in the server

**Status:** Accepted 2026-12-16 (owner)
**Date:** 2026-12-16
**Decides:** the stage K UI stack (framework, build tool, how the Go binary serves it)
**Builds on:** ADR-032, ADR-035, ADR-102, ADR-103

## Context

- The server is one Go binary (Echo). Until now it had no web UI and no Node step.
- ADR-102 §3 makes the UI one more API client: same session, same RBAC.
- The API issues an `HttpOnly`, `SameSite=Lax` session cookie (`internal/transport/http/v1/auth`) and refuses cross-origin writes made with it (`middleware.SameOrigin`).
- Every response gets `default-src 'none'` (`middleware.SecurityHeaders`); a handler that serves HTML sets its own policy.
- `/api` requests have a deadline (`MACHINARCHY_HTTP_REQUEST_TIMEOUT`, 25 s by default) and shutdown waits for open requests.
- The first release changes what is on screen while the person watches (selection, a run drawer, live output), and stage K8 adds editing forms.

## Decision

### 1. Stack

React and TypeScript, built by Vite, in `web/`. TanStack Query holds server data, React Router the routes. Plain CSS. No Tailwind, component library or global state library. Node is needed to build, never to run.

### 2. Serving

- `vite build` writes `web/dist`, embedded with `go:embed` (package `web`) and served by the API listener. A UI route that is not a file answers `index.html`; `/api`, health, metrics and API docs routes are unchanged. A binary built without the UI serves no UI.
- UI responses carry their own policy: `default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'`. `manifest-src` was added on 2026-12-23, for the icon on a phone's home screen.
- In development, Vite's server proxies `/api` to the Go server.

### 3. Live updates

Server-Sent Events, authenticated by the session cookie. A stream ends within the request deadline and the browser reconnects, so a revoked session stops receiving within one stream and no server timeout is lifted. Open streams end when the server shuts down. Since 2026-12-24 a server refuses more than 20 open streams of one user and 200 in total with 429, and the browser opens a refused stream again after a growing pause.

### 4. Colours and fonts

The colour source stays `docs/brand/tokens.css`, imported by the build; there is no copy, and a test refuses colour literals in the UI's own styles. Chakra Petch, Figtree and Martian Mono are bundled from the `@fontsource` packages (SIL OFL) and served from the binary.

## Consequences

- `make build` needs Node 22.12 or later; so do CI and the Dockerfile. The release workflow builds only the CLI, which holds no UI. `go build` and `go test` still work without it and produce a server without a UI.
- npm dependencies are a new supply chain to watch; versions are locked in `web/package-lock.json`.
- Each open page holds one or two long requests; over plain HTTP/1.1 a browser allows about six per server, so several tabs can queue.
- A live view asks the database about once a second (a run) or every few seconds (hosts) for each open page.

## Alternatives considered

- **templ and htmx:** no Node, everything testable from Go, the smallest page. Server-rendered pages would call services directly, or call the API from inside the server, which works against ADR-102 §3; live output, selection and the drawer need hand-written script anyway.
- **Svelte and Vite:** smaller output and less code than React, same build cost. Fewer people know it, and the design system's components are already written for React.
