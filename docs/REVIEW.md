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

## Phase 3 — HTML scraper — 2026-12-17

The owner approved Phase 3 after Phase 2. GitHub and the clean local
`migration/go` checkout agreed on `a56c1301c75b6dc549b76e76900e7ad3ac49eae1`.
`master` remained at `4ac94ad`. Re-read AGENTS.md, the plan and review, the
Node scraper and tests, the resource selectors, representative stored URL
strings and the Phase 2 config and HTTP client.

### Decisions before implementation

- Use `net/http` and the existing private client. Keep the Node User-Agent,
  the 15-second total HTTP deadline and the originally configured page as
  the base for links, even after redirects or with an HTML base element.
- Limit the final response to 4 MiB after transparent gzip decompression and
  allow up to five HTTP(S) redirects. The installed Node reference leaves
  Axios maxContentLength unlimited and follow-redirects allows 21 hops.
  Disallow redirects containing credentials and HTTPS downgrades. Reject
  HTTP 206 as well as non-2xx statuses. A partial list of files could corrupt
  a future snapshot. Do not request other compression formats. Treat HTML
  as UTF-8, as the existing scraper does.
- Propagate errors and cancellation with an empty result instead of Node's
  logged null. Reject invalid CSS before requesting a page. Summarize bad
  or non-HTTP(S) hrefs without logging their contents. Require a title and
  at least one valid link. The date selector and matching date are optional.
- Use `net/url` with explicit normalization for existing history keys,
  including lowercase hosts, IDNs, default ports and escaped query text.
  Skip malformed URLs and credentials in file links. This does not attempt
  full WHATWG parity for unconventional input such as malformed percent
  escapes or nonstandard IP literals.
- Reviewed goquery v1.14.0, Cascadia v1.3.5 and x/net v0.65.0. The standard
  library lacks an HTML5 tree builder and CSS matcher. Use goquery's two
  underlying pure-Go modules directly. Cascadia ParseGroup reports CSS errors
  and supports the descendant and adjacent-sibling combinators in the JSON.
  x/net/html supplies tree parsing and traversal. x/net/idna uses x/text
  v0.45.0 to serialize internationalized hosts compatibly with Node. No
  goquery wrapper or separate WHATWG parser. Reproduce the BSD notices with
  binary distributions in Phase 8.

### Implementation and findings

- Added `internal/scraper.Scrape`, URL normalization, a synthetic HTML fixture
  and Go tests. Added redirect policy to `internal/scraperhttp.NewClient`.
  The HTTP response streams through a limited reader into the HTML parser.
  An extra byte distinguishes an exact fit from an oversized page. Refuse
  unsupported Content-Encoding and early EOF. Traverse the DOM in document
  order and keep first occurrences. Preserve text within inline elements,
  separate matched elements and collapse ECMAScript whitespace.
- Added usage and limits to README.md. Pinned dependencies in go.mod/go.sum.
  `go list -m all` listed nine external modules in the build list. The actual
  `go list -deps -f '{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}' ./internal/scraper | sort -u`
  output contained only three external modules, the two direct modules
  and x/text. This is a package-level check, not a final binary benchmark.
- Compared the new fixture with the unmodified Node implementation. Ran
  `NO_PROXY='*' no_proxy='*' node --input-type=module -` with an inline
  loopback HTTP server redirecting /deposits/page to /other/landing, serving
  `internal/scraper/testdata/section.html` and calling `scrapeWebsite` with
  both checked-in selector sets. Both produced the same title, date and
  four ordered URLs as TestRepositorySelectors after accounting for the
  ephemeral port. Node emitted four individual warnings per resource. Go
  emitted one warning with count 4, without printing untrusted hrefs.
- Additional `node --input-type=module -` URL probes and regression tests
  found two issues after the first green suite. Go could change parentheses
  or decode an escaped slash in paths containing spaces or Cyrillic text.
  Escape raw components before resolving references to retain those keys.
  A malformed redirect containing dummy credentials could appear in the
  underlying HTTP client's error. Suppress that diagnostic and the outer
  URL while preserving transport, TLS and cancellation errors. The malformed
  Location check depends on the Go error prefix and has a regression test
  on both supported Go versions.
- Remaining limits include the chosen response and redirect caps, UTF-8
  input, and differences from browser URL parsing on unusual inputs.
  Both existing CSS configurations passed against synthetic HTML. No live
  pages were fetched and full production equivalence is still unverified.

### Verification performed

Linux amd64 with Go 1.27.5 unless specified. No VPS, live Treasury or SMTP
requests. For the previous Phase 2 commit, GitHub Actions run 49921332688
also passed all three Node jobs after publication.

| Command | Observed result |
| --- | --- |
| `go test -count=1 ./internal/scraper`, `go test -v -count=1 -cover ./internal/scraper` | Initial tests passed, including local HTTP/TLS, missing and malformed HTML, invalid selectors, cancellation, deadline, rejection of bad redirects, gzip size limit and interrupted response. |
| `go test -run 'TestRedirects\|TestHistoryKeys' ./internal/scraper` | First run with additional regression cases failed for malformed Location and three URL differences. Same command passed after fixes. |
| `gofmt -w internal/scraper internal/scraperhttp/client.go` and `gofmt -l internal` | Formatted changed Go files, no outstanding files. |
| `go mod tidy`, `go mod tidy -diff`, `go mod verify` | No pending module changes. All modules verified. |
| `go build ./...`, `go test ./...`, `go vet ./...`, `go test -race ./...` | Passed. Re-ran tests, vet and race after fixes. |
| `go test -count=1 -cover ./...` | config 99.3%, scraper 98.4%, scraperhttp 82.0% with per-package coverage. |
| `go test -count=1 -coverpkg=./... -coverprofile=../phase3.cover ./...` and `go tool cover -func=../phase3.cover` | 97.9% overall, including redirect policy at 100% via scraper integration tests. |
| `go test -shuffle=on -count=5 ./...` | All five repetitions passed. |
| `../compat/go/bin/go test ./...` | All packages passed with Go 1.26.12. |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` and `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...` | Both package builds passed. No arm64 execution or Go CLI yet. |
| `npm test` | Node v24.24.0, 85 passed, 0 failed, 0 skipped. |

Phase 3 DoD met locally. No Node source or test edits, no database or
resource changes, no delivery policy changes, deployment or merge.
Stop here pending approval for Phase 4 (storage).
