# Go migration — work plan

Baseline: Node.js kazna_watcher 2.0.0, master commit `4ac94adfd2f2cc6d5252e585dfe4ff6e3cd1fa73`.
Target: Linux VPS, short-lived Go binary launched by a systemd timer every five minutes. Existing Node.js implementation remains the reference during migration. Go 1.26 is the minimum toolchain; use the latest supported patch release in CI and production (prefer Go 1.27).

## Phase 1 — Preparation
- [x] Review repository layout, runtime, source and deployment documentation.
- [x] Create isolated migration branch and define development rules.
- [x] Initialize a dependency-free Go module; no executable yet.
- [x] Record baseline behavior, risks and validation gates.
DoD: documentation and go.mod on migration/go, no change to existing runtime or VPS. Compilation/test gates start with implementation in Phase 2.

## Phase 2 — Configuration and TLS
Read existing resources JSON and environment variable names; define explicit base directory semantics and .env handling for local/systemd use (environment overrides). Validate unique IDs, required selectors, URLs and SMTP config; define defaults. Build scraper client with system roots plus reviewed certs/*.pem and *.crt, TLS verification enabled, HTTP timeout 15s. Never apply custom roots to SMTP. Local TLS tests for trusted/untrusted/invalid certificates and hostnames.
DoD: config and TLS packages tested with valid/invalid inputs and local fixtures; no network calls to production.

## Phase 3 — Scraper
Use net/http and a reviewed, pinned CSS-selector HTML library (candidate: goquery). Preserve selectors, whitespace normalization, title/date, relative URL resolution and HTTP(S)-only ordered deduplication. Preserve required title/nonempty links behavior. Bound response size and redirects, validate status, handle cancellation and failures; document differences from Axios.
DoD: local HTTP fixture tests cover success, errors, redirects, relative URLs, duplicates, malformed HTML and optional date.

## Phase 4 — Storage
Keep {"parsedFiles":{"resource_id":["url"]}} JSON readable by both implementations. Protect the complete read-modify-write operation with a mutex. Atomic replacement in the same directory, secure file permissions, backup corrupt state with unique name; non-ENOENT I/O errors must not be interpreted as empty. Preserve first-run semantics and current snapshot comparison; consider explicit single-instance lock before production.
DoD: tests cover legacy fixture compatibility, missing/corrupt files, write failures, concurrent updates and race detector. No production database writes.

## Phase 5 — Mailer
Preserve SMTP_HOST, SMTP_PORT (587 default), SMTP_SECURE (implicit TLS or STARTTLS), SMTP_USER, SMTP_PASS, MAIL_FROM and MAIL_TO. Choose a minimal maintained SMTP implementation after review. Require encrypted authenticated SMTP, bounded connection/read/write deadlines, UTF-8 MIME and HTML escaping. Preserve recipient isolation; explicitly resolve partial-success policy before changing existing behavior (currently any successful delivery marks the snapshot processed).
DoD: local SMTP fixtures for success, TLS, auth, timeout, recipient failure and escaping; no real emails.

## Phase 6 — Orchestration and CLI
Run one cycle and exit; parallelize resources with bounded concurrency and isolate failures. Preserve first-run no-email behavior, config reload per run, notification-before-state-update and retry after total delivery failure. Handle shutdown with bounded graceful completion; define exit status for partial failure. Ensure no overlapping runs against shared state.
DoD: integration tests for baseline semantics, cancellation, concurrent resources, no update, first run, delivery failure and database errors.

## Phase 7 — Tests and benchmarks
Port the relevant Node tests (10 test files at baseline); test both versions against identical local fixtures. Run gofmt, go test ./..., go vet ./..., go test -race ./..., and existing npm tests. Measure peak RSS, CPU, elapsed time, HTML parsing and installation size for equivalent one-shot cycles; compare Node daemon idle separately from timer-based designs. Record hardware, toolchains, repetitions and measurements; no speculative performance claims.
DoD: actual results logged, parity verified, remaining differences explicitly accepted.

## Phase 8 — Packaging and deployment
Makefile with build/test/install-related targets; Go binary plus configuration/certificates, systemd oneshot service and timer, existing kazna user and /var/lib/kazna-watcher state, restrictive permissions, no inbound ports. Preserve /opt/kazna-watcher deployment compatibility and environment file. Test service/timer with systemd-analyze verify where available; CI builds Linux amd64/arm64; document backup, switching without overlapping jobs, and rollback. Never apply to VPS during development.
DoD: reproducible build and documented deployment/rollback, verified in isolated environment or blockers documented.

## Phase 9 — Final review
Review security, reliability, dependencies and measured results; preserve Node reference until explicit approval. Remove obsolete Node code only after parity and approval; no merge/deploy without owner authorization.
DoD: review signed off, known limitations recorded, approved migration ready.

## Baseline contract
- Immediate startup and five-minute schedule; overlapping jobs skipped.
- Two configured Treasury sections, parallel fetching and independent failures.
- CSS title/files/date, 15-second HTTP timeout, extra CA certificates.
- New resource records initial links silently; existing resource emails only on new URLs; snapshot stored after at least one recipient succeeds or when no recipients configured. Total delivery failure leaves old snapshot.
- JSON storage uses atomic rename; malformed JSON is backed up; other read errors propagated.
- Graceful shutdown, UTC logs, SMTP connection/greeting/socket timeouts, no inbound HTTP.
- Existing paths and variables are documented in README.md and DEPLOY.md; keep backwards compatibility or document an approved change.
