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

## Hugo Documentation with Lotus Docs Theme

When creating or updating documentation sites that use the [Lotus Docs](https://github.com/colinwilson/lotusdocs) Hugo theme, follow these rules:

### Content Structure

- Documentation pages live under `docs/content/docs/`.
- Each **section** is a directory containing an `_index.md` file. The `_index.md` serves as the section header in the sidebar — keep it short (title, description, one-liner intro). **Do NOT put full page content here.**
- Actual navigable pages must be **separate `.md` leaf files** inside the section directory. These are what users click on in the sidebar.
- A section with only `_index.md` and no child `.md` files will appear in the sidebar but have **nothing to expand into** — the nav will look broken.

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
- The `[params.docs]` section controls sidebar behaviour (icons, TOC, breadcrumbs, etc.).
- The `[[menu.primary]]` entry defines the top nav bar link to the docs section.
- The site root `content/_index.md` is the homepage; use `docs/layouts/index.html` to redirect `/` → `/docs` if the site is docs-only.

### Adding a New Section

1. Create the directory: `docs/content/docs/my-section/`
2. Add `_index.md` with a short intro and the section weight.
3. Add one or more child `.md` files with the actual content.
4. Never create a section with only `_index.md` — it won't be navigable.

### Reference

Use the `~/Git/golem/docs/` repository as a working reference implementation of this pattern.

### Required Layout Overrides

The default Lotus Docs theme renders section headers as expand-only toggles — clicking them expands the section but does NOT navigate to the page. To fix this, copy the layout overrides from `~/Git/golem/docs/layouts/` into the new repo's `docs/layouts/` directory:

```
docs/layouts/
├── _default/baseof.html
├── docs/list.html                    # Renders _index.md content above child cards
├── partials/docs/sidebar.html        # Makes section headers clickable <a> links
├── partials/docs/head.html
├── partials/docs/top-header.html
├── partials/head.html
└── partials/header.html
```

Update `sidebar.html` to change the branding (logo path, alt text, brand text) for the new project. Without these overrides, sidebar navigation will appear broken.
