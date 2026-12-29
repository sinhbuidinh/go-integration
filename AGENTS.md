# AGENTS.md — Repository Guardrails for Codex Orchestration

## 1. Git & Pull Request Rules (Non-Negotiable)
- Never commit, push, or merge directly to `master`, `main`, or the configured `base_ref`.
- All work must stay inside the assigned `git worktree` and task branch.
- Push only to the assigned task branch. Never force-push.
- Do not run `git reset --hard` or `git clean -fd` unless explicitly instructed by the orchestrator script.
- Keep commits atomic and scoped to the task goal.
- Never bypass branch protections or change repository protection settings.
- Create only Draft Pull Requests targeting `master`. If the configured target differs, stop and report the mismatch.
- Never mark a PR ready for review, approve it, enable auto-merge, add it to a merge queue, or merge it by any means (including `gh pr merge`).
- After creating a Draft PR, report its URL and stop work on that task. Only humans may approve and merge PRs.

## 2. Role Boundaries & Handoff Contracts
- **Planner:** Read-only analysis. Output valid JSON matching `.orchestrator/schemas/spec.schema.json`. Keep `scope_files` explicit (use globs/prefixes for new test files when appropriate).
- **Builder:** Implement strictly within `scope_files` and `acceptance_criteria`. Do not alter unrelated modules, DB schemas, or auth/security boundaries unless listed in `scope_files`.
- **Verifier:** Independent QA pass. Never return `PASS` if deterministic gates failed, if there are `out_of_scope_files`, or if secrets/unsafe migrations are introduced.

## 3. Verification & Quality Gates
- Run the task's required lint, typecheck, contract/unit tests, and build commands before finishing.
- Report exact commands executed and their outcomes; never fabricate pass results.
- Prefer strict typing, DTO/schema validation, dependency injection, and deterministic error handling over ad-hoc workarounds.

## 4. Security & Secrets
- Never commit `.env`, credentials, API keys, private keys, or customer/production dumps.
- Treat any rate-limit, `429`, or quota-exhaustion error as a hard stop condition—do not loop retries.

## 5. Night Shift & Quarantine Discipline
- Leave runtime artifacts (`runs/`, `quota.json`, `alerts.log`, `quarantine/`, lock files) untouched in git tracking.
- Out-of-scope edits will be quarantined before Draft PR creation; address root causes in `scope_files` rather than fighting the guard.
