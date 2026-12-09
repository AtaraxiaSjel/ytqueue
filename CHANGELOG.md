# Changelog

Notable user-visible changes. The server and the extension are versioned
independently; each release ships one component unless stated otherwise.

## Server

### [Unreleased]

### [1.0.0] - 2026-12-09

First stable release. The HTTP API, database schema, and configuration
contract are covered by the 1.x compatibility promise.

#### Changed

- The player stays in view while a long queue scrolls on desktop.
- The sidebar shows queue and history as tabs, keeps the tab bar in view
  while the list scrolls, and remembers the active tab.
- The header stays pinned on desktop and now holds the language switch,
  reachable without scrolling to the page bottom.
- The queue tabs use short labels that fit on one line in both languages.
- The player no longer shifts upward on the first scroll; it is pinned from
  the start of the page.

### [0.1.0] - 2026-12-09

#### Added

- Self-hosted queue server with SQLite (WAL) storage, SSE live updates, and an
  embedded web UI.
- Queue history with play, defer, skip, return, and forget actions.
- ru/en web interface catalogs.
- Nix flake, static build, and NixOS module.

## Extension

### [Unreleased]

### [1.0.0] - 2026-12-09

First stable release. No functional changes since 0.1.0.

### [0.1.0] - 2026-12-09

#### Added

- Firefox MV3 extension with page, link, and thumbnail context menus, a
  popup, and an options page.
- Queue selection, extension token support, and ru/en interface catalogs.
