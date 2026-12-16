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
