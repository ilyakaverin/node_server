# Migration review log

## Phase 1 — 2026-12-17

Baseline master: `4ac94adfd2f2cc6d5252e585dfe4ff6e3cd1fa73`. Migration branch: migration/go.

Reviewed repository tree, README.md, package.json, index.js, commands/process-resource.js, commands/run-resources.js, configuration/resources.json, utils/scraper.js, utils/db.js, utils/job.js, utils/mailer.js, utils/formatter.js, utils/load-env.js, utils/paths.js, workflow and relevant DEPLOY.md sections. Existing test files enumerated, not fully reviewed or executed.

Findings:
- Two HTTP pages per cycle, network-bound work, no incoming server; one-shot timer is a better fit than resident daemon.
- Five direct npm dependencies. Go module starts with zero dependencies; candidate HTML and SMTP dependencies to be reviewed separately.
- Current JSON read-modify-write uses synchronous Node operations. Go concurrency requires explicit locking; atomic rename alone is insufficient.
- Partial SMTP success currently marks snapshot processed; other recipients may miss updates. Preserve until a documented policy decision.
- Preserve additional CA behavior for scraper only; verify Go TLS compatibility against fixtures. No production connectivity check performed.
- Existing formatter hand-escapes HTML; use context-aware templates and test attributes and MIME encoding.
- Current deployment is hardened systemd service using kazna user and /var/lib/kazna-watcher. Keep persistent state and plan rollback.

Changes in Phase 1: AGENTS.md, docs/WORK_PLAN.md, docs/REVIEW.md, go.mod. No changes to JS implementation, database, certificates or deployment.

Verification actually performed: GitHub read of master branch and recursive tree; source/document inspection; branch creation confirmed by GitHub. Local available Go reports go1.23.2 linux/amd64 (older than target), Node reports v22.16.0. Official Go release documentation reviewed for supported major releases 1.26 and 1.27. No Go packages yet; no build, tests, race check, npm tests, benchmarks or deployment run. Toolchain/CI validation belongs to Phase 2 onward.

Next: Phase 2 — configuration and TLS, with tests. No VPS access or changes, no real emails, no merge.

## Phase 2 — Configuration and TLS — 2026-12-17

Starting point verified on GitHub and in the local checkout: `migration/go` at
`cf164efb543688ad0ac007e38d5dd740ad725ddc`, parent and `master` at
`4ac94adfd2f2cc6d5252e585dfe4ff6e3cd1fa73`. Read AGENTS.md, the plan, this
log, README.md, DEPLOY.md, the Node implementation, all ten JS test files,
resources, certificate documentation and fixtures before implementation.

### Decisions and intentional differences from Node

- The caller must supply the absolute installation directory (normally the
  directory containing the executable, e.g. `/opt/kazna-watcher`). Resolve
  relative paths there, independent of the working directory. Read an optional
  `.env` on each load. Process variables, including explicitly empty ones,
  win without modifying the process environment. In particular, retain the
  systemd `DB_PATH` override. Reject unreadable or malformed files instead of
  silently falling back to a different set of resources or recipients.
- Validate the complete nonempty resource list before use. Preserve exact IDs
  and CSS text. Require a description, title and files selectors, and an
  absolute HTTP(S) URL without embedded credentials. The date is optional.
  CSS syntax belongs to Phase 3.
- Preserve recipient order, duplicates and the empty-recipient mode. Require
  complete authentication and valid addresses when mail is enabled. Reject
  malformed SMTP settings up front, including an explicitly invalid port
  (Node can silently fall back to 587) or an ambiguous TLS flag. Never include
  credentials or raw dotenv lines in diagnostics. This phase makes no delivery
  or snapshot decisions. Partial delivery still counts as success in Node,
  with possible missed notifications for failed recipients. Changing that
  policy requires the owner's approval.
- Add PEM-encoded CAs to a private copy of system roots for the scraper only,
  including the reviewed intermediates to handle missing chain links. A missing
  directory means system roots only. Reject malformed or non-CA files rather
  than silently accepting a partial trust configuration. Verify names, chain
  and dates during the handshake. The 15-second client timeout covers the
  whole request including redirects and body reads, unlike Axios timeouts.

### Implementation and findings

- Added `internal/config` for one-shot loading of all nine existing environment
  variables and the original JSON shape. Defaults are `configuration/resources.json`,
  `database.json`, port 587, STARTTLS, and `MAIL_FROM=SMTP_USER`. With recipients,
  one malformed address invalidates the configuration before the run. With
  none, SMTP credentials are optional. Duplicate IDs and IDs with leading or
  trailing whitespace are rejected to avoid changing a history key silently.
- The dotenv reader accepts comments, export, quoted and multiline values,
  CRLF, and double-quoted newline escapes. It does no expansion. This covers
  the documented deployment format. Exact parity for every undocumented
  dotenv edge case has not been established. Input limits are 64 KiB for
  `.env`, 1 MiB for resources and 1 MiB across CA files. Enforced the CA limit
  while reading so a concurrent change in file size cannot bypass it.
- Added `internal/scraperhttp.NewClient` with an independent transport and
  case-insensitive `.pem`/`.crt` discovery. Require regular files (including
  no symlinks) and validate all CA blocks. The operator controls the trusted
  directory. As in Node, tests pin the repository fingerprints, while the
  installed directory can contain other locally reviewed CAs. Never point
  system-wide trust variables at this directory.
- Ported relevant cases from run-resources, index, mailer, scraper and certs
  tests. Reused the Node TLS fixture. Verified all three repository CA
  fingerprints and signatures against the existing reference and checked
  current validity of the root and at least one intermediate. The 2022
  intermediate expires on 2027-03-06. The 2024 intermediate remains valid
  through 2029-07-19. No check against a live Treasury server or certificate
  issuer was attempted.
- Updated README.md and certs/README.md. No changes to Node source or tests,
  tracked resources, database, certificate material, deployment, CI or go.mod.
  No external Go dependencies.

### Verification performed

The workspace's original `go version` failed because `/usr/bin/go` was an
unrelated application. Used temporary official Linux amd64 archives in the
workspace after checking SHA-256 against the Go downloads manifest. No system
installation. Primary toolchain `go version` reported go1.27.5 linux/amd64,
with `GOTOOLCHAIN=local`.

| Command | Observed result |
| --- | --- |
| `npm ci --ignore-scripts --no-audit --no-fund --fetch-retries=1 --fetch-timeout=30000` | Installed 53 packages from the existing lock. npm warned about its environment's http-proxy setting and deprecated whatwg-encoding. |
| `npm test` | Node v24.24.0, 85 passed, 0 failed, 0 skipped. |
| `go test -count=1 -cover ./internal/config` and `go test -count=1 -cover ./internal/scraperhttp` | Both targeted runs passed during development. |
| `gofmt -w internal/config internal/scraperhttp` and `gofmt -l internal` | Formatted both packages. No files listed afterwards. |
| `go test ./...` | Both packages passed, including loopback HTTP and TLS, unknown CA, trusted CA, bad name, expiry, invalid bundles and unchanged default HTTP and independent TLS trust. |
| `go vet ./...` | Exit 0, no diagnostics. |
| `go test -race ./...` | Both packages passed on linux/amd64. |
| `go test -count=1 -cover ./...` | 99.3% statement coverage for config and 92.6% for scraperhttp. |
| `go test -shuffle=on -count=5 ./...` | Both packages passed all repetitions. |
| `../compat/go/bin/go test ./...` | Both packages passed with go1.26.12 linux/amd64. |
| `go list -m all` | Only the project module. |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` | Package compilation passed. |
| `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` | Cross-compilation passed. No arm64 execution. |

Phase 2 DoD met locally. Tests used local fixtures only. No SMTP protocol
implementation or live mail, no production access, database operations on
live state, deployments, benchmarks, merge or master changes. No Go executable
yet. Stop here pending owner approval for Phase 3 (HTML parser).
