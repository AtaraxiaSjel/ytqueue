# Changelog

Notable user-visible changes. The server and the extension are versioned
independently; each release ships one component unless stated otherwise.

## Server

### [Unreleased]

#### Changed

- The player stays in view while a long queue scrolls on desktop.
- The sidebar shows queue and history as tabs, keeps the tab bar in view
  while the list scrolls, and remembers the active tab.
- The header stays pinned and now holds the language switch, so it is
  reachable from anywhere on the page.

### [0.1.0] - 2026-12-09

#### Added

- Self-hosted queue server with SQLite (WAL) storage, SSE live updates, and an
  embedded web UI.
- Queue history with play, defer, skip, return, and forget actions.
- ru/en web interface catalogs.
- Nix flake, static build, and NixOS module.

## Extension

### [Unreleased]

### [0.1.0] - 2026-12-09

#### Added

- Firefox MV3 extension with page, link, and thumbnail context menus, a
  popup, and an options page.
- Queue selection, extension token support, and ru/en interface catalogs.
