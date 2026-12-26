# Golem Developer Documentation

This is the documentation site for developers working on Golem. i.e. This is not meant to be a replacement for Confluence docs that are visible to non-devs. The content from here is not likely to be used by the documentation team for customer use. 

The site is built using [Hugo](https://gohugo.io/), a fast and flexible static site generator with the [Lotus Docs](https://github.com/colinwilson/lotusdocs) theme.

## Getting Started

### Prerequisites

- Go https://go.dev/dl/
  - Note: Do NOT use `sudo apt install golang-go` as it may provide an outdated version. If you already did this, first remove it using `sudo nala remove golang-go`.
  - Install the latest Go using `sudo snap install go --classic` on Linux 
- Git — if the module fetch fails on the first build, see [Troubleshooting](#troubleshooting)
- [Hugo](https://gohugo.io/getting-started/installing/) — the **Extended** build is
  **required**, not merely recommended: the Lotus Docs theme is SCSS-based, and a
  non-extended Hugo fails the build with `you need the extended version to build
  SCSS/SASS`.
    * On Windows: `winget install Hugo.Hugo.Extended`
    * Match the version CI uses (see `HUGO_VERSION` in
      `.github/workflows/docs-link-check.yml`) if you are reproducing a CI failure.

### Local Development

Clone the repository if you haven't already:

```bash
git clone https://github.com/duplicateguid/golem.git
cd golem
```

To serve the documentation locally:

```bash
cd docs
./local-hugo
```

This will start a local server at `http://localhost:1313/` with live reload enabled. As you edit files, the browser will automatically refresh to reflect your changes.

### Updating

To update the theme version, you can run:

```bash
go mod tidy
```

This will ensure that the latest theme version is used when hugo next builds the site.

## Documentation Structure

The documentation is organized in the following structure:

```
docs/
├── content/          # Main content files
├── static/           # Static assets like images
├── themes/           # Hugo themes
└── hugo.toml         # Hugo configuration
```

## Theme

This documentation uses the [Lotus Docs theme](https://github.com/colinwilson/lotusdocs) which provides:

- Responsive design
- Nested sections
- Search functionality
- Dark mode support
- And more features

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

Use the Hugo version that CI pins, `HUGO_VERSION` in `.github/workflows/docs-link-check.yml`,
for this check. Newer Hugo releases resolve some root-relative links themselves, so a link that
CI reports as broken can pass locally on a newer Hugo.

`hugo --gc` rewrites `go.mod`/`go.sum` and prunes `resources/_gen`, and the build writes
`docs/public/`. None of that belongs in a docs PR — check `git status` and revert those
before committing.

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

**`failed to load modules` … `git: 'remote-https' is not a git command`** — the theme is a
Hugo Module, so the first build shells out to `go get`, which shells out to `git ls-remote`
over HTTPS. In some environments (notably ones where `git` is a wrapper or shim rather than
a distro package) that nested invocation fails while the *same* `git ls-remote` run by hand
succeeds.

Workaround: put a distro git first on `PATH` for the build.

```bash
PATH=/usr/bin:$PATH hugo --gc --minify --baseURL "/golem/" --destination public/golem
```

The mechanism was not pinned down — only that the failure is reproducible with the wrapper
git on `PATH` and disappears with `/usr/bin` in front. So treat the workaround as verified
and the cause as open; `which -a git` is the place to start if you need to dig.

**`this feature is not available in your current Hugo version`** — you are on a
non-extended Hugo. See [Prerequisites](#prerequisites).
