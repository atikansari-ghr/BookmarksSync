# Help & Guides content

This folder is the single source for the in-app **Help & Guides** page and for these guides as you read them on GitHub. The server embeds it at build time (`docs/guides/embed.go`), so the guides work without internet access.

- `user/`: guides every signed-in account can read.
- `admin/`: guides only administrators can read. The server refuses these articles, their images and their search results to everyone else.
- `*/images/`: screenshots for that audience, made by `tests/browser/screenshots.mjs` with the demo account and synthetic data.

## Article format

Each article starts with front matter:

```
---
title: Short title
summary: One sentence shown on the topic card and in search.
icon: one of the icon names in web/src/help/icons.tsx
order: 10
keywords: comma, separated, search, words
screen: /the-app-page-it-explains
tour: optional walkthrough id from web/src/help/tours.ts
related: user/other-slug, admin/other-slug
---
```

The body uses a small Markdown subset: `#` to `###` headings, paragraphs, `-` and `1.` lists, `**bold**`, `` `code` ``, fenced code blocks, links, images, and `> **Note:**` or `> **Warning:**` callouts. A link to another guide is written `[text](user/slug)`. Describe only behavior that the app actually has, and use example.com names and RFC 5737 addresses in examples.

`go test ./internal/help` checks every article: its front matter, links, related topics, images, private addresses, and that each `screen` is an app page. The web test `src/test/help.test.tsx` checks that each `tour` and every walkthrough target (`data-tour`) still exists. Screenshots are regenerated with `tests/browser/screenshots.mjs`; see `tests/browser/README.md`.
