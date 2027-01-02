# Golem Documentation

This is the source of the Golem documentation site. Its readers are the people who use Golem to build, publish and
deploy their projects. It also holds the pages for people who work on Golem itself, such as
[Contributing](content/docs/contributing/_index.md).

The site is built using [Hugo](https://gohugo.io/), a static site generator, with the
[arcane-docs](https://github.com/duplicateguid/arcane-docs) theme.

## Getting Started

### Prerequisites

Install [mise](https://mise.jdx.dev) and Git, clone the repository, then install the pinned
tools from the repository root:

```bash
git clone https://github.com/duplicateguid/golem.git
cd golem
mise install
```

[`mise.toml`](../mise.toml) pins Go, Hugo and Dart Sass. Go fetches the theme, which Hugo
loads as a module, and Dart Sass compiles the theme's SCSS. The theme needs Hugo 0.170.0 or
later. From that release there is one Hugo build, with no separate "extended" edition to pick.

The commands in this guide expect those tools on your `PATH`. If mise is not
[activated](https://mise.jdx.dev/getting-started.html#activate-mise) in your shell, put
`mise exec --` in front of them.

### Local Development

To serve the documentation locally:

```bash
cd docs
./local-hugo
```

This will start a local server at `http://localhost:1313/` with live reload enabled. As you edit files, the browser will automatically refresh to reflect your changes.

### A local build changes `go.mod`

`docs/go.mod` names no dependency. Each build adds a `require` line for the theme to it, so the
file shows as modified in your checkout. **Do not commit that change**: without the line, a fresh
build, CI included, takes the newest theme release. Restore the file, from the repository root, with:

```bash
git restore docs/go.mod
```

Hugo also writes `docs/go.sum`, which Git ignores.

### Updating

There is no theme version to update in this repository: a build without the `require` line
already uses the newest release. If your checkout still has the line from an earlier build,
restore `docs/go.mod` and build again.

The tool versions are pinned in `mise.toml`. The Hugo and Dart Sass versions there are repeated
in `.github/workflows/docs-link-check.yml`, `.github/workflows/golem-docs.yaml` (each with a
checksum for Dart Sass) and `content/docs/ci-cd/reusable-workflows.md`, so change them
together.

## Documentation Structure

The documentation is organized in the following structure:

```
docs/
├── content/          # Pages: the home page, the docs and the blog
├── data/             # landing.yaml, the content of the home page
├── layouts/          # This site's own layouts: home page, blog and the callout and blood-banner shortcodes
├── assets/           # custom.css and the logo
├── static/           # Images and favicons, copied as they are
├── archetypes/       # Templates for a blog post and a decision record
├── go.mod            # Go module file that Hugo needs to fetch the theme
├── hugo.toml         # Hugo configuration, including the theme import
└── local-hugo        # Starts the local server
```

## Writing pages

A section is a directory under `content/docs/` with an `_index.md`. Keep that file to a short introduction: the
theme shows it above cards for the child pages, and the sidebar header links to it. Put the content in separate `.md`
files beside it. A new section needs the directory, its `_index.md` and at least one page.

Each page starts with TOML front matter:

```toml
+++
title = "Page Title"
description = "One-line summary."
icon = "developer_mode"   # a Google Material Symbols name, https://fonts.google.com/icons
draft = false
toc = true
weight = 110              # order in the sidebar, lowest first
+++
```

## Theme

The theme is [arcane-docs](https://github.com/duplicateguid/arcane-docs), imported as
`udit.ca/arcane-docs` in `hugo.toml`. It is a layer over
[Lotus Docs](https://github.com/colinwilson/lotusdocs) that brings in Lotus Docs itself, so the
site imports one module. It provides, among other things:

- Dark mode and search
- Colours and bundled fonts
- Nested sections, with sidebar headers that link to their page
- Tags
- An archetype for a page

The layouts and styles of the docs pages come from the theme, so there is no copy of them here.
This repository holds only the home page, the blog, their styles, the callout and blood-banner
shortcodes and its own blog and decision record archetypes. `_merge = "deep"` and the
`proxy` line in `hugo.toml` are both needed; the
[theme's README](https://github.com/duplicateguid/arcane-docs#using-it-in-a-site) says why and
lists the settings a site can change. Make a change to the look of the docs pages in the theme's
repository, not by copying one of its layouts here.

## Adding a language

A language that `gol` can build needs a page, `content/docs/languages/<language>.md`, with the same
headings as the others, and a row in the table of `content/docs/languages/_index.md`. Add the files
and settings its build demands to `languageRequirements` in
[`language_docs_test.go`](../projects/golem/tests/integration/docsagreement/language_docs_test.go).
That test fails when a page or a row is missing, and when a listed file or setting is no longer
named by the page or by the source.

## Commands in code blocks

Every `gol` command and flag in a code block of the docs or the root README must exist in the CLI, and every command
must have a row in the list on the [Command Map](content/docs/cli-reference/command-map.md). Plugin commands are not
checked: they are named in `pluginCommands` in
[`docs_commands_test.go`](../projects/golem/tests/integration/docsagreement/docs_commands_test.go), so add a new
plugin, or an example plugin name, there.

## Contributing

To contribute to the documentation:

1. Create a feature branch from the main branch
2. Make your changes
3. Test locally with `./local-hugo`
4. Run the link check below — it is a required PR check
5. Submit a pull request

### Running the link check locally

Docs PRs are gated by `.github/workflows/docs-link-check.yml`, which builds the site and
validates every internal link **including anchor fragments**. A renamed heading that
invalidates a `../page/#anchor` link elsewhere fails this check. It builds the site under
`/golem/`, as GitHub Pages serves it, so a link that leaves that base path (such as one
starting with `/`) fails too. It also fails if a feature box on the home page has no link;
that step is only in the workflow. To run the link check locally:

```bash
go install github.com/wjdp/htmltest@v0.17.0

cd docs
rm -rf public               # files from an earlier build could hide a broken link
hugo --gc --minify --baseURL "/golem/" --destination public/golem
htmltest                     # reads docs/.htmltest.yml, exits non-zero on a broken link
```

Use the Hugo version that `mise.toml` pins, which matches `HUGO_VERSION` in the workflow. Newer
Hugo releases can resolve some root-relative links themselves, so a link that CI reports as broken
can pass locally on a newer Hugo.

The build changes `docs/go.mod`; [do not commit that](#a-local-build-changes-gomod). Its other
output, such as `docs/public/`, is ignored by Git.

## Blog

The site has a blog, **Golem Weekly**, under `content/blog/`. It is linked from the top
navigation and published at `/blog/`.

- **Writing a post by hand.** From the repository root:

  ```bash
  hugo new content --source docs blog/YYYY-MM-DD-my-post.md
  ```

- **Linking to docs pages.** A post is outside the docs section, so the link render hook that
  resolves Markdown links such as `[Getting Started](/docs/getting-started/)` does not apply to
  it. Link to a docs page from a post with the `relref` shortcode, for example
  `[Getting Started]({{< relref "/docs/getting-started" >}})`, so the link keeps the site's base path.

- **Publishing.** Fill in each section, set `author` and `description`, change
  `draft = true` to `draft = false` in the front matter, and merge the pull request. Drafts
  are left out of the published site; preview them locally with `hugo server -D`.

The blog layouts live in `layouts/blog/` and `layouts/partials/blog/`, and their styles are
in the Blog block of `assets/css/custom.css`.

## Troubleshooting

**`Dart Sass not found`** — the `sass` executable is not on `PATH`. Run `mise install`, and
build through `mise exec --` if mise is not activated. See [Prerequisites](#prerequisites).

**`Module "udit.ca/arcane-docs" is not compatible with this Hugo version`** — the Hugo on your
`PATH` is older than 0.170.0. A `TOCSS` error about needing the extended version follows it; the
cause is the old Hugo, so use the pinned one.

**`406 Not Acceptable` while loading modules** — Hugo asked `udit.ca` for the theme directly.
Check that the `proxy` line under `[module]` is still in `hugo.toml`.
