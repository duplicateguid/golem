---
applyTo: "**"
excludeAgent: "cloud-agent"
---

# Code Review: Consequential Defects Only

These are reporting criteria for code review, not relaxed authoring standards.
Report actionable defects introduced or materially worsened by this PR, not
opportunities to polish otherwise acceptable code.

## Reporting threshold

Report a finding only when all of these are true:

- The changed code causes or exposes a concrete defect.
- A realistic triggering condition produces consequential impact.
- Repository evidence supports the claim after checking relevant callers,
  validation, defaults, and existing safeguards.
- The impact warrants changing this PR before merge.

Prioritize incorrect behavior, credible security vulnerabilities, data loss,
broken supported API contracts, deployment failures, and material reliability
or performance regressions. Rare but credible high-impact failures qualify.
Confidence and impact are separate: certainty about a nitpick is not importance.

## Do not report

- Formatting, naming preferences, comment wording, or documentation polish.
- Optional refactoring, abstraction, deduplication, constant extraction, or
  alternative implementations with equivalent behavior.
- Hypothetical robustness concerns without a supported triggering scenario.
- Missing tests or coverage percentages alone; identify the specific
  consequential behavioral risk or defect in the tests instead.
- Pre-existing issues that this PR does not materially worsen.
- Coding-standard deviations without a consequential defect.

Incorrect documentation or configuration is reportable when following it would
cause a concrete operational, compatibility, or security problem.
These criteria do not waive required CI checks or human approval requirements.

## Findings and follow-up reviews

- Explain the triggering condition, resulting failure, and supporting code
  evidence. Avoid speculative "might be safer" suggestions.
- Consolidate comments that share the same root cause.
- When prior review context is available, do not repeat an addressed or explicitly
  declined finding unless new evidence demonstrates a remaining consequential
  defect. Changed wording or line numbers alone are not new evidence.
- Accept a correct fix even if a different implementation is preferable; do not
  request its reversal without identifying a concrete remaining defect.
- If nothing meets the threshold, produce no actionable findings.

For example, `gol deploy` reporting success without pushing any images qualifies.
Extracting an otherwise correct string literal into a constant does not.
