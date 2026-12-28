# User-Level Copilot Instructions

## Engineering Standards

### Planning & Delegation

Any implementation plan must be designed so that independent actions can be executed in parallel by a fleet of agents. Break work into discrete, non-overlapping tasks with clearly defined inputs and outputs. Avoid serial dependencies where parallel execution is possible.

### Cognitive Complexity

All code written must have a cognitive complexity under 15 per function. Prefer early returns, guard clauses, and decomposition into smaller functions over deeply nested or branching logic.

### Unit Testing & Coverage

All code written must have corresponding unit tests. Target a minimum of 85% code coverage. Tests should cover the happy path, edge cases, and error conditions. If a function is non-trivial, it needs a test.

### No String Literal Duplication

Do not duplicate string literals in code. Extract repeated strings into named constants, variables, or configuration values. This applies to error messages, keys, URLs, format strings, and any other literal that appears more than once.

### Filesystem Paths

Never hard-code the configuration directory. Resolve it through
`config.ConfigDir()` / `config.ConfigFilePath()`, which honour the `--config`
flag, the `GOLEM_CONFIG_DIR` environment variable, and the per-user XDG default
(`~/.config/golem` on Linux). Golem must remain fully usable as a
non-root user, so a step that genuinely requires root (for example writing to
`/etc/docker/certs.d`) should degrade to a warning rather than abort the
command.

### Documentation Updates

If a git repository contains documentation (e.g. a `docs/` directory, README, or similar), assess whether significant code changes warrant documentation updates. Update docs when:
- Public APIs, CLI commands, or configuration options change
- New features or behaviors are introduced
- Existing documented behavior is modified or removed

This assessment must happen for every significant code change, even if the conclusion is that no doc update is needed.

---

## Hugo Documentation with the arcane-docs Theme

When creating or updating a documentation site that uses the [arcane-docs](https://github.com/duplicateguid/arcane-docs) Hugo theme, follow these rules. The theme is a layer over [Lotus Docs](https://github.com/colinwilson/lotusdocs) and brings it in, so a site imports only arcane-docs.

### Starting a Site

In a repository without a `docs/` directory, run `gol generate docs`. It writes the Hugo configuration, a `go.mod`, starter pages and, if the repository has no mise configuration, a `mise.toml` with the tools the build needs.

To move an existing site to the theme, follow [Moving an existing docs site to arcane-docs](https://duplicateguid.github.io/golem/docs/cli-reference/generate/#moving-an-existing-docs-site-to-arcane-docs).

### Theme Import

The layouts, styles and archetypes come from the theme. **Never copy layouts from the theme, from Lotus Docs or from another site into `docs/layouts/`**: a copy overrides the theme and stops receiving its fixes. `docs/hugo.toml` imports the theme:

```toml
# Take the theme's settings for anything this file leaves out.
_merge = "deep"

[module]
# Hugo fetches modules without Go's public proxy unless told to use it.
proxy = "https://proxy.golang.org,direct"
[[module.imports]]
path = "udit.ca/arcane-docs"
```

- Keep both the `_merge` and the `proxy` line.
- `docs/go.mod` holds only its `module` and `go` lines. A build adds a `require` line for the theme. Do not commit it, unless the site is meant to stay on one theme version.
- Do not commit `docs/go.sum`.

### Content Structure

- Documentation pages live under `docs/content/docs/`.
- Each **section** is a directory containing an `_index.md` file. Its sidebar header links to the section's page, which shows the text of `_index.md` above cards for the child pages. Keep that text to a short introduction.
- Put the actual content in **separate `.md` leaf files** inside the section directory. The sidebar lists them under the section.

```
docs/content/docs/
├── _index.md                        # Docs landing page
├── getting-started/
│   ├── _index.md                    # Section header (short intro only)
│   ├── prerequisites.md             # ← Leaf page (clickable in sidebar)
│   └── deployment.md                # ← Leaf page (clickable in sidebar)
└── configuration/
    ├── _index.md                    # Section header (short intro only)
    ├── overriding-values.md         # ← Leaf page
    └── helm-values-reference.md     # ← Leaf page
```

### Frontmatter

Every page needs a `+++` TOML frontmatter block with at minimum:

```toml
+++
title = "Page Title"
description = "One-line summary shown in nav."
icon = "material_icon_name"          # Google Material icon
draft = false
toc = true
weight = 110                         # Controls sidebar ordering
+++
```

- **weight**: Section `_index.md` gets a base weight (e.g., 100, 200, 300). Child pages get weights within that range (e.g., 110, 120) to control ordering.
- **icon**: Use [Google Material Symbols](https://fonts.google.com/icons) names (snake_case).

### Hugo Config (`hugo.toml`)

- Set `title` to the project name.
- The `[params.docs]` section sets the site name in the sidebar, the logo and the edit links. It also controls icons, TOC, breadcrumbs, etc., which have defaults in the theme: set one only to change it.
- The `[[menu.primary]]` entry defines the top nav bar link to the docs section.
- The theme redirects `/` to `/docs/`. A site that wants its own home page adds `docs/layouts/index.html`.

### Adding a New Section

1. Create the directory: `docs/content/docs/my-section/`
2. Add `_index.md` with a short intro and the section weight.
3. Add one or more child `.md` files with the actual content.

### Reference

Golem's own site is a working example: [`docs/`](https://github.com/duplicateguid/golem/tree/main/docs) in its repository. The theme's [README](https://github.com/duplicateguid/arcane-docs#readme) lists the settings and shortcodes.
