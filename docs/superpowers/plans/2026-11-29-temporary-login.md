# Temporary DocFlow Login Implementation Plan

> **For agentic workers:** Use superpowers:subagent-driven-development to implement and review this plan. Steps use checkbox syntax for tracking.

**Goal:** Show a Thai email and password login when an unauthenticated user opens DocFlow before university SSO is connected.

**Architecture:** Go owns temporary credentials, revocable sessions, and API authorization. Next.js uses the same-origin `/backend` rewrite and checks the Go session before showing protected pages. A feature flag selects the temporary flow, and required SSO takes precedence.

**Tech stack:** Next.js App Router, React, Gin, Go standard library.

## Global constraints

- Use one temporary account configured on the server through `TEMP_AUTH_EMAIL` and `TEMP_AUTH_PASSWORD`. Set `TEMP_AUTH_ENABLED=true` and `AUTH_REQUIRED=false` to enable it. Keep credentials out of source and browser-visible configuration.
- Keep `/` as the dashboard URL for authenticated users. Show login at `/` for guests. Redirect guest visits to internal app pages to `/`.
- Keep the existing SSO and local development behavior when temporary mode is off. In temporary mode authenticate the Go API independently of Next.js, and keep Go's existing roles and user context.
- Use normal DocFlow branding, Thai copy, labeled fields, and feedback for pending, bad credentials, throttling, and service unavailability.
- Preserve existing workspace changes. Read relevant installed Next.js documentation before code changes.

## Review focus

- Missing, expired, revoked, and forged sessions must never expose document data or accept identity headers in temporary mode.
- A backend or configuration failure must leave protected pages and API data inaccessible.
- Preserve `/health` readiness in temporary mode and check behavior with existing rewrites and deployment environment.
- Verify login and logout through the browser-facing origin, including session cookie transport across the rewrite.

## Task 1 — Deliver the temporary sign-in flow

- [x] Add Go tests for valid and invalid credentials, session lifecycle, role and identity, rejected identity headers, and preserved legacy auth behavior. Run the tests before implementation.
- [x] Implement `POST /api/v1/auth/login`, `GET /api/v1/auth/session`, and `POST /api/v1/auth/logout`. Login sets an expiring HttpOnly SameSite cookie. Logout revokes the Go session. Enforce same-origin mutations, bounded credential input and rate limiting, HTTPS cookies outside local development, and no-store responses. The configured email provides the existing user identity and temporary accounts use the existing `ADMIN` role.
- [x] Add the Next.js guest route guard and responsive Thai login form. Update the shell logout in temporary mode, then return to `/`. Keep static assets and the explicit `/backend` rewrite working.
- [x] Add configuration examples and deployment wiring needed to run the feature, using `WEB_ORIGIN` as the allowed browser origin. Document the setup and SSO switch without adding a default password.
- [x] Run `go test ./...`, `npm test`, lint for changed frontend files, and `npm run build`. Check the guest, wrong-password, login, protected API, and logout flow through Next.js.

The browser flow passed in Edge against Next.js, Go, and an isolated MySQL database. On Windows, `TestProfilePhotoPathIsSafeForAnyUserID` also fails on the unchanged base revision. The Go suite passes when that test is skipped.
