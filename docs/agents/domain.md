# Domain Docs

How the engineering skills should consume this repo's domain documentation when exploring the codebase.

## Before exploring, read these

- **`docs/content/docs/contributing/adrs/`** — read ADRs that touch the area you're about to work in.

If no ADR covers the area, **proceed silently**. Don't flag its absence; don't suggest creating one upfront.

## File structure

Single-context repo:

```
/
├── docs/content/docs/contributing/adrs/
│   ├── _index.md
│   └── <decision>.md    # one file per ADR, named after its title
└── projects/
```

## Flag ADR conflicts

If your output contradicts an existing ADR, surface it explicitly rather than silently overriding:

ADRs have no numbers, so cite them by title:

> _Contradicts the ADR "Core and Plugin Boundary" — but worth reopening because…_
