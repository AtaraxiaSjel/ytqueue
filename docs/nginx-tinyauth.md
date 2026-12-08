# Nginx + Tinyauth deployment

This document is a deployment example, not part of the NixOS module. Adapt names,
addresses, certificates, and the local-IP allowlist to the actual host.

## Topology

```
client ── HTTPS ──► Nginx ── /, /api/* ── auth_request ──► Tinyauth
                       │
                       ├── /api/ext/* (no auth_request, IP allow + X-Ext-Token)
                       │
                       └── proxy_pass ──► ytqueue 127.0.0.1:8080
```

The Go service does not know about Tinyauth, cookies, or users. It listens on
loopback. Tinyauth protects the browser UI and `/api/*`. `/api/ext/*` is deliberately
outside `auth_request`; it is protected by the Nginx IP allowlist and the optional
`EXT_TOKEN`.

## 1. Server configuration

Generate the extension token outside the Nix store. For a manually managed file,
use a persistent path such as `/etc/ytqueue/ext-token`: `/run` is a tmpfs, so a
file written there by hand disappears after a reboot.

```bash
install -d -m 700 /etc/ytqueue
openssl rand -hex 32 > /etc/ytqueue/ext-token
chmod 600 /etc/ytqueue/ext-token
```

A secret manager can create the file instead; pass the path it exposes:

- sops-nix: `/run/secrets/<name>`, or `config.sops.secrets."ytqueue-ext-token".path`
  in the module.
- agenix: `/run/agenix/<name>`, or `config.age.secrets."ytqueue-ext-token".path`.
  Note that agenix uses `/run/agenix`, not `/run/secrets`.

In the NixOS module:

```nix
services.ytqueue = {
  enable = true;
  port = 8080;
  # A path string, not a Nix path literal: a path literal would be copied into
  # the Nix store. Use the path exposed by the secret manager here.
  extTokenFile = "/etc/ytqueue/ext-token";
  queues = {
    sender = "Sender";
    viewer = "Viewer";
  };
};
```

The module loads the file with systemd `LoadCredential` and passes the fixed path
`--ext-token-file /run/credentials/ytqueue.service/ext_token`. `LoadCredential`
is read by systemd before the service sandbox starts, so a root-owned `0600` file
in `/etc` works with `DynamicUser = true`, and the token is not put in
`/nix/store`. The option type is `nullOr str`; passing a Nix path literal such as
`./ext-token` is rejected on purpose, because it would be copied into the store.
The service trims surrounding whitespace, so the newline left by
`openssl rand > file` is harmless, but a file containing an internal newline is
rejected.

For simple setups the module also accepts
`environmentFile = "/run/secrets/ytqueue.env";` with a line such as
`EXT_TOKEN=<token>`. A non-empty `--ext-token-file` or `EXT_TOKEN_FILE` wins over
the direct `EXT_TOKEN` value.

If you do not set `extTokenFile` and do not set `EXT_TOKEN`, `/api/ext/*` is open
to every client allowed by Nginx. That is acceptable only on a trusted LAN. Even
then, POST endpoints require `Content-Type: application/json`; this blocks the
simple cross-site `text/plain` write shape.

## 2. Nginx

Replace `queue.example.com`, `auth.example.com`, and the upstream addresses.
The local-IP allowlist is mandatory because `/api/ext/*` bypasses Tinyauth. The
example was syntax-checked with nginx 1.30.8; `http2 on` requires nginx 1.25.1 or
newer.

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name queue.example.com;

    ssl_certificate     /etc/ssl/queue.example.com/fullchain.pem;
    ssl_certificate_key /etc/ssl/queue.example.com/privkey.pem;

    # Local network only. Add Tailscale/LAN ranges as needed.
    allow 127.0.0.1;
    allow ::1;
    allow 192.168.0.0/16;
    allow 10.0.0.0/8;
    allow 172.16.0.0/12;
    deny all;

    client_max_body_size 64k;

    # The app sets this on /q HTML itself; the server-level header also covers
    # /static, error pages and API responses. Duplicate identical values are
    # harmless. Do not use `no-referrer`: YouTube's embed can fail with error 153.
    add_header Referrer-Policy "strict-origin-when-cross-origin" always;

    # Optional CSP. YouTube's iframe API needs script/frame/img sources.
    # add_header Content-Security-Policy "default-src 'self'; script-src 'self' https://www.youtube.com https://s.ytimg.com; frame-src https://www.youtube.com; img-src 'self' data: https://i.ytimg.com; connect-src 'self'; style-src 'self'" always;

    # Browser UI: protected by Tinyauth. Tinyauth answers the auth subrequest
    # with JSON plus an absolute X-Tinyauth-Location; error_page turns that into
    # the browser redirect.
    location / {
        auth_request /tinyauth;
        auth_request_set $redirection_url $upstream_http_x_tinyauth_location;
        error_page 401 403 =302 $redirection_url;

        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header Connection "";
        proxy_pass http://127.0.0.1:8080;
    }

    # UI API: protected by Tinyauth, but return 401 instead of a cross-origin
    # 302. An already-open UI tab detects the expired session and shows a
    # re-login banner; a 302 would surface as a CORS/network error. The Go
    # service itself has no auth and no 401 path for these routes.
    # Keep this a plain prefix (no `^~`) so the SSE regex below still wins.
    location /api/ {
        auth_request /tinyauth;

        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header Connection "";
        proxy_pass http://127.0.0.1:8080;
    }

    # SSE: same auth as the UI, but no buffering and a long read timeout.
    # The app sends X-Accel-Buffering: no and a 25 s heartbeat; the timeouts
    # below must stay well above the heartbeat. This regex location must repeat
    # auth_request because it does not inherit directives from `location /`. No
    # error_page redirect: an expired session must return 401 to the
    # EventSource/probe.
    location ~ ^/api/queues/[^/]+/events$ {
        auth_request /tinyauth;

        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header Connection "";
        proxy_pass http://127.0.0.1:8080;

        proxy_buffering off;
        proxy_cache off;
        gzip off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }

    # Extension API: NO auth_request. Nginx IP allow above is the network gate;
    # the Go binary checks X-Ext-Token if a token is configured and answers 401
    # with JSON code `ext_token_required` (no WWW-Authenticate) on mismatch.
    location /api/ext/ {
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
        proxy_set_header Connection "";
        proxy_set_header X-Ext-Token $http_x_ext_token;
        proxy_pass http://127.0.0.1:8080;
    }

    # Optional local health check, outside Tinyauth.
    location = /healthz {
        allow 127.0.0.1;
        allow ::1;
        deny all;
        proxy_pass http://127.0.0.1:8080;
    }

    # Tinyauth forward-auth subrequest.
    location = /tinyauth {
        internal;
        proxy_pass http://127.0.0.1:3000/api/auth/nginx;

        proxy_pass_request_body off;
        proxy_set_header Content-Length "";

        # Overwrite, never forward a client-supplied X-Original-URL.
        proxy_set_header X-Original-URL $scheme://$http_host$request_uri;
        proxy_set_header X-Original-Method $request_method;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $http_host;
        proxy_set_header X-Forwarded-Uri $request_uri;
    }
}
```

Notes:

- `location /api/ext/` is a longer prefix than `/api/` and wins. It does not
  inherit `auth_request` from `location /` or `location /api/`. The trailing
  slash matters: a request to `/api/ext` (no slash) is matched by the protected
  `/api/` location instead.
- The Go binary has no concept of Tinyauth or sessions and has no `401` path for
  `/q/*` or the UI `/api/*` routes; only `/api/ext/*` answers `401` itself. Login
  redirects and API `401`s are produced by nginx: `location /` converts the auth
  subrequest's `401`/`403` into a `302` with `error_page … =302`, while `/api/`
  and the SSE location leave the `401` untouched. For nginx, Tinyauth answers
  failed auth subrequests with JSON, never with a browser redirect;
  `X-Tinyauth-Location` must be an absolute URL or the `error_page` target would
  redirect back into a protected location and end as `401`. A Tinyauth `500` is
  not remapped and surfaces as `500`.
- The `401` body on `/api/` is nginx's own HTML error page, not the Go JSON error
  shape and not Tinyauth JSON. The UI reads only the status (`401`, `403`, or an
  opaque redirect) to detect an expired session. Tinyauth ACL denials arrive as
  `403` and are treated the same way.
- The SSE response sets `Content-Type: text/event-stream`,
  `Cache-Control: no-cache, no-transform`, and `X-Accel-Buffering: no`, sends
  `retry: 3000`, writes a `: ping` comment every 25 seconds, and flushes every
  frame. `proxy_read_timeout` and `proxy_send_timeout` must stay above the
  heartbeat; `gzip off` is required because compression buffers, and
  `proxy_buffering off` is still needed in addition to `X-Accel-Buffering: no`.
  Auth is checked when the stream opens, not for each event. On shutdown the
  server cancels the stream and closes it within the 5 second shutdown window.
- Keep `location /api/` a plain prefix (no `^~`), otherwise the SSE regex location
  is skipped. The SSE regex location needs its own `auth_request` block; do not
  merge it into `location /api/` without repeating the auth directives.
- `EventSource` cannot read the `401` status; after two consecutive SSE failures
  the UI probes `GET /api/queues/{q}` and shows the re-login banner if that
  returns `401`/`403` or an opaque redirect. Polling fallback runs every 10
  seconds while the stream is down.
- When a token is configured, a missing or wrong `X-Ext-Token` returns `401` JSON
  with code `ext_token_required` and message `valid X-Ext-Token header required`;
  there is deliberately no `WWW-Authenticate` header, so browsers do not open a
  basic-auth prompt. The explicit `proxy_set_header X-Ext-Token` is redundant
  (nginx forwards the header by default) but documents the contract. With no
  token configured the whole subtree is open.
- The extension sends `credentials: "omit"` and `redirect: "manual"`. It does not
  depend on the Tinyauth cookie. If the proxy redirects or returns 401/403, the
  extension shows `AUTH`; this means the `/api/ext/` location is misconfigured or
  the token is wrong.
- Nginx does support `auth_request off;`. This example keeps auth per-location for
  clarity; if you move `auth_request` to `server` level, add `auth_request off;` to
  `/api/ext/` (and to `/healthz`).
- All POST requests to `/api/ext/` must use `Content-Type: application/json`. This
  blocks the simplest cross-site `text/plain` write even when the token is empty.
- The app sets `Referrer-Policy: strict-origin-when-cross-origin` on `/q` HTML
  responses itself; the server-level `add_header` also covers `/static/*`, the
  `401`/`404` paths, and API responses. HTML replies therefore carry two identical
  headers, which is harmless. Any `add_header` inside a location drops the
  server-level header for that location, so if you enable the commented CSP,
  repeat `Referrer-Policy` there (or use an `include` snippet). Never switch to
  `no-referrer`: the YouTube embed can fail with error 153.
- `GET /healthz` is served by the Go process: `200` with body `ok`, or `503` with
  body `database unavailable` when SQLite is unreadable. It is outside Tinyauth
  and restricted to loopback by the matching location. `/` redirects to the first
  queue with `302`, and an unknown `/q/<id>` is a plain `404`; both sit behind the
  `location /` login redirect for browsers.
- If Nginx is behind another proxy, configure `real_ip` and Tinyauth trusted
  proxies; otherwise the IP allowlist and Tinyauth ACLs may see the wrong address.

## 3. Tinyauth

The Tinyauth endpoint used by the forward-auth subrequest is
`/api/auth/nginx`. Set the app URL and trusted proxy:

```ini
TINYAUTH_APPURL=https://auth.example.com
TINYAUTH_AUTH_SECURECOOKIE=true
TINYAUTH_AUTH_TRUSTEDPROXIES=127.0.0.1
TINYAUTH_AUTH_USERS=...
```

- `TINYAUTH_AUTH_TRUSTEDPROXIES` must include the address Nginx uses to reach
  Tinyauth (loopback or the Docker network subnet).
- Tinyauth scopes its session cookie to the parent domain of `TINYAUTH_APPURL`;
  wildcard subdomain cookies are controlled by
  `TINYAUTH_AUTH_SUBDOMAINSENABLED`. The UI and its `/api/` calls are same-origin,
  so the cookie is sent; the extension uses no cookie at all.
- The nginx forward-auth endpoint answers failed auth subrequests with JSON
  (`401`/`403`/`500`), never with a browser redirect; the
  login/unauthorized/error URL is in the absolute `X-Tinyauth-Location` header.
  The `auth_request_set`/`error_page` pair above creates the browser redirect.
- When the session expires in an already-open UI tab, `/api/` returns `401`; the
  UI shows the re-login banner and stops reconnecting. New page navigations still
  get the `302` login redirect from `location /`.
- If the UI is on a subdomain and Tinyauth on another, keep the cookie domain
  consistent with the `TINYAUTH_APPURL` setup. The app does not care about the
  cookie domain.

## 4. Extension configuration

In the extension options:

- Server URL: `https://queue.example.com`
- Token: the contents of the configured token file (for example
  `/etc/ytqueue/ext-token`, the sops-nix `/run/secrets/...` path, or the agenix
  `/run/agenix/...` path), or leave empty if the server has no token. The server
  trims surrounding whitespace but rejects a file with an embedded newline.
- Click “Загрузить очереди”; `GET /api/ext/queues` should return the queue list.

If the extension shows `AUTH`:

1. Check that `/api/ext/` in Nginx has no `auth_request` (or has
   `auth_request off;` if auth is set at server level).
2. Check that the request reaches the Go service (Nginx access log, service log).
3. Check the token matches exactly; the server trims surrounding whitespace but
   rejects an embedded newline.
4. Check that the client IP is in the Nginx allowlist.
5. If the proxy redirects to Tinyauth anyway, the request is being matched by the
   protected `location /` or a regex location; fix the location precedence or add
   `auth_request off;` to `/api/ext/`.

## 5. Direct mode (no Nginx/Tinyauth)

For development or a trusted single host:

```bash
nix develop
go run ./cmd/ytqueue --addr 127.0.0.1:8080 --queue sender:Sender --queue viewer:Viewer
```

Open `http://127.0.0.1:8080/q/sender`; configure the extension with
`http://127.0.0.1:8080`. Without `EXT_TOKEN`, `/api/ext/*` is open on loopback.

## 6. Backups

The SQLite database is `/var/lib/ytqueue/ytqueue.db`; the store runs in WAL mode.
The preferred backup is SQLite's online backup, which is safe while the service
is running:

```bash
install -d -m 700 /var/backups
sqlite3 /var/lib/ytqueue/ytqueue.db ".backup '/var/backups/ytqueue-$(date +%F).db'"
sqlite3 /var/backups/ytqueue-$(date +%F).db "PRAGMA integrity_check;"
```

The last command prints `ok` for a healthy copy. For a plain file copy, stop the
service first so the WAL is checkpointed and the database is closed; copying only
the main file while the service is writing can lose WAL changes:

```bash
systemctl stop ytqueue
install -m 600 /var/lib/ytqueue/ytqueue.db /var/backups/ytqueue-$(date +%F).db
systemctl start ytqueue
```

The `-wal` and `-shm` files exist only while the database is open, or after an
unclean shutdown. On a clean stop, the main file is complete on its own.

Restore with the unit stopped:

```bash
systemctl stop ytqueue
rm -f /var/lib/ytqueue/ytqueue.db-wal /var/lib/ytqueue/ytqueue.db-shm
install -m 600 /var/backups/ytqueue-2026-01-01.db /var/lib/ytqueue/ytqueue.db
chown --reference=/var/lib/ytqueue/ /var/lib/ytqueue/ytqueue.db
systemctl start ytqueue
```

The module uses `DynamicUser = true`: the service runs under a dynamic UID, and
the state directory is backed by `/var/lib/private/ytqueue` with
`/var/lib/ytqueue` as a symlink. Database files are mode `0600`. A root-owned
restored file is not readable by the service until ownership is reapplied as
shown. systemd applies state-directory ownership at startup, so stop the unit
before replacing the file.
