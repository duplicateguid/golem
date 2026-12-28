# ai-accelerators

`instructions/golem.instructions.md` is retained deliberately, and is currently
unreferenced by any build.

Golem used to embed it and install it to `~/.copilot/golem-instructions/`,
pointing the Copilot CLI at that directory via `COPILOT_CUSTOM_INSTRUCTIONS_DIRS`.
That mechanism never worked: the exported value was colon-joined and the Copilot
CLI splits the variable on commas, so the directory was never read. The install
path has been removed rather than repaired.

The content itself was installed to disk on machines that ran the old code path,
but was never loaded into any Copilot session, so it has never had any effect.
No decision has been made yet about where it should live going forward. It is
kept here so that decision is still available. The options are:

- move it into this repo's `.github/instructions/` or `AGENTS.md`, where it is
  repo-scoped and loads with no environment-variable machinery at all; or
- have golem write it to `~/.copilot/instructions/`, an always-read path that
  needs no environment variable — accepting that it would then apply to every
  Copilot session on the machine, in every repository; or
- delete it as obsolete. Its first half largely restates this repo's
  `.github/copilot-instructions.md` — cognitive complexity, documentation
  updates, parallel sub-agent execution — adding only a string-literal
  duplication rule and an explicit 85% coverage target. Its second half is a
  general guide to writing Hugo docs with the arcane-docs theme. All it says
  about golem is to start a site with `gol generate docs`, where to find the
  steps for moving an existing one, and that golem's own docs are an example.

Until one is chosen, nothing consumes this directory.
