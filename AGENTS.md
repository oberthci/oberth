# Oberth contributor guide

Oberth is a thin CI/CD front door over Kubernetes and Argo Workflows.

- Implement changes with [FIX](docs/dev/FIX.md).
- Review changes with [REVIEW](docs/dev/REVIEW.md), including its TRIZ checks.
- Oberth never schedules, queues or retries on its own; Argo owns execution.
- No back-compat shims, aliases or sunset code.
- Add no new run statuses, badges, labels or layouts. Every UI list row is one line.
- Keep reasons at most 40 characters, refusals 80 and remedies 120, each readable whole.
- Keep security checks at the small boundary, in one layer.
- Follow the project's commit identity; no AI attribution lines.

Final gate on the committed tree: `hack/rw-gate.sh <worktree> <base-sha>`.
Use `hack/report-check.sh <report>` to validate the FIX report before declaring READY.
