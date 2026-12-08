# ytqueue

[![CI](https://github.com/AtaraxiaSjel/ytqueue/actions/workflows/ci.yml/badge.svg)](https://github.com/AtaraxiaSjel/ytqueue/actions/workflows/ci.yml)

A small self-hosted watch-later queue for sharing YouTube links. Each queue has a pending
list and a recent history; videos play in an embedded YouTube player and live
updates arrive over SSE. Storage is a single SQLite file, the web UI is embedded
in the Go binary, and a Firefox MV3 extension adds "send to queue" actions
to YouTube pages.

## Requirements

- Nix with flakes enabled (recommended). The dev shell provides Go, `web-ext`,
  `sqlite`, and the rest of the tooling.
- Without Nix: Go 1.27.3 or newer for the server; Firefox 142+ for the
  extension.

## Quick start (development)

```bash
nix develop
go run ./cmd/ytqueue --queue sender:Sender --queue viewer:Viewer
```

Open <http://127.0.0.1:8080/q/sender>. `/` redirects to the first configured queue.
The database is created at `./ytqueue.db` in the current directory.

Without `--queue` flags the server starts with the default queues `sender` ("Sender")
and `viewer` ("Viewer").

## Build and run

With Nix:

```bash
nix build .#default
./result/bin/ytqueue
```

With the Go toolchain only:

```bash
nix develop -c env CGO_ENABLED=0 go build ./cmd/ytqueue
./ytqueue
```

`--version` prints the binary version.

## Configuration

- `--addr` (default `127.0.0.1:8080`), `--db` (default `./ytqueue.db`),
  `--recent-limit` (default `20`), `--log-level` (default `info`).
- Queues are configured with repeatable `--queue id:label` flags. IDs must match
  `[a-z0-9][a-z0-9_-]{0,31}`; labels may contain spaces, `:` and Unicode.
  Passing any `--queue` flag replaces the defaults instead of extending them.
- `YTQ_ADDR`, `YTQ_DB`, `YTQ_RECENT_LIMIT`, `YTQ_LOG_LEVEL`, and `YTQ_QUEUES`
  mirror the flags; flags win over environment variables.
- To require a token on the extension endpoints, set `EXT_TOKEN` or pass
  `--ext-token-file` pointing at a file that contains the token (a trailing
  newline is ignored). The file takes precedence when both are present. Without
  either, `/api/ext/*` is unauthenticated, so keep it behind the deployment
  boundary.
- Queue rules are summarized above.

## Firefox extension

```bash
nix develop -c web-ext lint --source-dir extension
nix develop -c web-ext build --source-dir extension --artifacts-dir dist --overwrite-dest
```

The build produces `dist/youtube_queue-0.1.0.zip`. To try the extension without
signing it, open `about:debugging#/runtime/this-firefox`, choose
"Load Temporary Add-on…", and select `extension/manifest.json`. Temporary
add-ons are removed when the browser restarts.

In the extension options:

1. Set **Адрес сервера** to the server base URL, for example
   `http://127.0.0.1:8080`. HTTP is accepted for localhost; use HTTPS for a
   remote host.
2. Set **Токен расширения** to the token contents when the server has one
   configured, otherwise leave it empty.
3. Choose the interface language if needed, click **Загрузить очереди**, tick
   the queues to expose, then **Сохранить**.

The walkthrough quotes the Russian labels; the same controls are shown in the
selected language. The web UI switches language with the footer `RU | EN`
toggle; the extension options have an **Interface language** dropdown where
Auto follows the browser UI language. The choice is stored locally, and queue
labels are never translated.

On YouTube, the page, link, and thumbnail context menus show the localized
**Отправить в очередь** (“Send to queue”) followed by the enabled queue labels.

## Releases

Server and extension versions are independent: server tags are `vX.Y.Z`,
extension tags are `ext-vX.Y.Z`. GitHub Actions builds and publishes both. See
[docs/release.md](docs/release.md).

## Deployment

- Nginx with Tinyauth in front of the web UI, with `/api/ext/` bypassing
  authentication for the extension:
  [docs/nginx-tinyauth.md](docs/nginx-tinyauth.md).
- The same document covers a direct, no-proxy setup, token file locations, and
  SQLite backups.
- The NixOS module (`nixosModules.default`, options under `services.ytqueue`,
  including `extTokenFile` via `LoadCredential`) is described in
  [nix/module.nix](nix/module.nix).

## Development checks

```bash
nix develop -c go test ./...
nix develop -c go vet ./...
nix develop -c env CGO_ENABLED=0 go build ./cmd/ytqueue
nix develop -c web-ext lint --source-dir extension
nix develop -c actionlint
nix flake check
nix fmt -- --ci
```

The same commands run in CI (`.github/workflows/ci.yml`).



## License

MIT — see [LICENSE](LICENSE).
