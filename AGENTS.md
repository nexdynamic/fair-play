# Development instructions

Assume sem is installed. When inspecting changes, use `sem diff --format json` for working-tree changes and `sem diff --staged --format json` before commits to reason at function/class/method level and distinguish cosmetic from structural edits. Use `--no-cosmetics` when you want to suppress formatting/comment-only changes.

When a changed entity may affect callers or cross-file behaviour, use `sem impact <name> --json` with `--file <path>` when the entity name is ambiguous, or `--entity-id <id>` from `sem diff --format json` when available. `sem graph` is repo-wide in this version, so use `sem graph --json` or `sem graph --format json` instead of `sem graph --entity <name>`. Use `git diff` only for line-level context.

# Interaction responsiveness

Show visible feedback on the next paint for controls that start network, database or player work. Give reversible actions such as Like an immediate local result and reconcile it with the server. Keep unrelated controls available while work is pending. When an action affects external playback, acknowledge it immediately and show the transition until the player confirms the actual track. Keep provider waits and repeated queries out of the path to that feedback.

When changing an interaction that crosses the network, verify it with a deliberately delayed response. Test rapid repeat input and failure recovery. For playback, measure user intent, command dispatch and player confirmation separately so the UI delay and audio startup delay can be investigated independently.

# Pull requests

Follow [CONTRIBUTING.md](CONTRIBUTING.md) when you open or update a pull request. Fill in every section of `.github/pull_request_template.md`: `gh pr create --body` skips the template, so include the sections yourself. Take real screenshots from the mock server for any visible change, and say so if you couldn't. Write the release note for people who use Fair Play, not for people who read its code.
