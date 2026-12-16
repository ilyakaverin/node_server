# Instructions for agents

Read docs/WORK_PLAN.md and docs/REVIEW.md before making changes. Work only on migration/go until the owner explicitly approves merging. Do not change master, open a deployment, access VPS hosts, use production SMTP credentials or send real notifications during development.

- Complete one phase at a time. Keep the existing Node.js implementation and its tests intact until parity, benchmarks and final approval.
- Prefer the Go standard library, explicit errors, small packages and bounded I/O. Justify dependencies and pin versions with go.mod/go.sum. Use supported Go releases and pure-Go dependencies where practical.
- Preserve existing resource configuration, environment variable names and JSON database compatibility; document intentional behavior changes before implementation.
- Never disable TLS verification. Scope additional CA trust to the scraper, not the global system or SMTP. Never log credentials.
- Use local HTTP/TLS/SMTP fixtures and temporary database files for tests. Protect concurrent database read-modify-write operations, and do not start competing jobs against the same state.
- Run gofmt, go test ./..., go vet ./..., and go test -race ./... when applicable. Record the exact commands and actual results, including failures or skipped checks, in docs/REVIEW.md. Do not claim unexecuted tests passed.
- Update documentation and tests with each change; commit only the current phase's scope. Do not deploy or merge without explicit approval.
