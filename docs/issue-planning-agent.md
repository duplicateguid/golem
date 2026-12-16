# Issue Planning Agent

The **Issue Planning Agent** is a GitHub Actions workflow (`.github/workflows/issue-planning-agent.yml`) that uses the **GitHub Copilot CLI** (`@github/copilot` npm package) to act as an automated planning assistant on GitHub issues.

---

## What the Workflow Does

1. **Triggers** when an issue is opened or labeled with `needs-plan`, or when a human comments on an issue that already carries the `needs-plan` label.
2. **Checks out** the repository (full history) so Copilot CLI can run `git` commands for additional context.
3. **Installs** the Copilot CLI via `npm install -g @github/copilot`.
4. **Gathers context**: fetches the issue title, body, and all prior comments and builds a conversation transcript.
5. **Reads** `.github/copilot-instructions.md` to inject the repo's planning conventions (documentation, testing, code quality, execution strategy) into the system prompt.
6. **Calls Copilot CLI** in non-interactive mode (`-p`, `--no-ask-user`, `-s`) with the full conversation as the prompt, writing output to `/tmp/copilot_output.txt`.
7. **Parses** a structured JSON block from the Copilot CLI response.
8. **Acts** based on the status:
   - **`needs_clarification`** — posts Copilot's question(s) as a new issue comment and waits for a human reply (which re-triggers the workflow).
   - **`plan_ready`** — appends a `## Implementation Plan` section to the issue body, removes the `needs-plan` label, adds the `planned` label, assigns the issue to `copilot-swe-agent`, and posts a confirmation comment.

---

## Conversation Loop

```
┌──────────────────────────────────────────────────────┐
│  Human creates/labels issue with "needs-plan"        │
└─────────────────────────┬────────────────────────────┘
                          │
                          ▼
┌──────────────────────────────────────────────────────┐
│  Workflow: Copilot CLI analyses full conversation    │
│  (system prompt = copilot-instructions.md context)   │
└─────────────────────────┬────────────────────────────┘
                          │
              ┌───────────┴───────────┐
              ▼                       ▼
   needs_clarification           plan_ready
              │                       │
              ▼                       ▼
  Posts question as         Appends plan to issue body
  issue comment             Removes "needs-plan" label
              │             Adds "planned" label
              ▼             Assigns copilot-swe-agent
  Human replies →                    │
  workflow re-triggers               ▼
  (loop)                  copilot-swe-agent opens a PR
```

The loop terminates automatically when:
- Copilot CLI decides it has enough information and returns `plan_ready`.
- More than **10 bot comments** have already been posted (max-iterations guard — a warning comment is posted and `needs-plan` is removed).

---

## Required Manual Setup

### 1. Copilot CLI Authentication (no PAT required)

Copilot CLI inference authenticates with the built-in Actions token
(`github.token`) using the GitHub-to-service (S2S) token exchange — there is **no
`COPILOT_PAT` secret to create or rotate**. Any job that runs Copilot CLI must:

1. Grant the `copilot-requests: write` permission in its `permissions:` block.
2. Set these on the step that invokes `copilot`:

   ```yaml
   env:
     COPILOT_GITHUB_TOKEN: ${{ github.token }}
     S2STOKENS: "true"
     GITHUB_COPILOT_INTEGRATION_ID: agentic-workflows
   ```

The org must have **"Allow use of Copilot CLI billed to the organization"**
enabled (see the org-level policy note below). Inference is then billed to the
organization rather than to an individual PAT owner.

### 2. Create the Required Labels

Ensure the following labels exist in the repository (**https://github.com/duplicateguid/golem/labels**):

| Label | Purpose | Suggested Color |
|---|---|---|
| `needs-plan` | Triggers the planning agent | `#d876e3` (purple) |
| `planned` | Issue has a finalized plan | `#0e8a16` (green) |

### 3. Enable Copilot Coding Agent (for automatic PR creation)

To allow `copilot-swe-agent` to pick up planned issues and open PRs:

- Go to **Repository Settings → Copilot → Coding agent** and ensure it is enabled.

### 4. Org-Level Copilot CLI Policy

If `duplicateguid` manages Copilot at the org level, an admin must permit Copilot CLI usage under **Organization Settings → Copilot → Policies** and enable **"Allow use of Copilot CLI billed to the organization"** so that `github.token`-based (S2S) inference is authorized.

---

## Security Considerations

| Concern | Mitigation |
|---|---|
| **Inference auth** | Copilot CLI inference uses the Actions `github.token` via the S2S exchange, scoped by the `copilot-requests: write` permission — no long-lived PAT is stored or needs rotating. |
| **Issue mutations** | Comments, labels, and assignments use the `GITHUB_TOKEN` provided by Actions, which is automatically scoped to the current repository. |
| **Shell tool access** | `--allow-tool='shell(git:*)'` permits only `git` sub-commands for repo context — no `rm`, `curl`, or arbitrary shell execution. |
| **Bot loop prevention** | The workflow explicitly skips comments authored by `github-actions[bot]` so it never replies to its own output. |
| **Max iterations** | After more than 10 bot comments the workflow stops and asks for human review, preventing runaway API usage. |
