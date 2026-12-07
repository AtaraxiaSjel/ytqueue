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

Generate the extension token outside the Nix store. With sops-nix/agenix, let the
secret manager create `/run/secrets/ytqueue-ext-token` at boot. For a manually
managed file, use a persistent path such as `/etc/ytqueue/ext-token`: `/run` is a
tmpfs, so a file written there by hand disappears after a reboot.

```bash
install -d -m 700 /etc/ytqueue
openssl rand -hex 32 > /etc/ytqueue/ext-token
chmod 600 /etc/ytqueue/ext-token
```

In the NixOS module:

```nix
services.ytqueue = {
  enable = true;
  port = 8080;
  # A path string, not a Nix path literal. For sops-nix/agenix use the path
  # produced by the secret manager, e.g. config.sops.secrets."ytqueue-ext-token".path.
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
The service trims trailing whitespace, so the newline left by
`openssl rand > file` is harmless.

If you do not set `extTokenFile` and do not set `EXT_TOKEN`, `/api/ext/*` is open
to every client allowed by Nginx. That is acceptable only on a trusted LAN. Even
then, POST endpoints require `Content-Type: application/json`; this blocks the
simple cross-site `text/plain` write shape.

## 2. Nginx

Replace `queue.example.com`, `auth.example.com`, and the upstream addresses.
The local-IP allowlist is mandatory because `/api/ext/*` bypasses Tinyauth.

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

    # Do not use `no-referrer`: YouTube's embed can fail with error 153.
    add_header Referrer-Policy "strict-origin-when-cross-origin" always;

    # Optional CSP. YouTube's iframe API needs script/frame/img sources.
    # add_header Content-Security-Policy "default-src 'self'; script-src 'self' https://www.youtube.com https://s.ytimg.com; frame-src https://www.youtube.com; img-src 'self' data: https://i.ytimg.com; connect-src 'self'; style-src 'self'" always;

    # Browser UI: protected by Tinyauth. HTML navigation redirects to login.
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
    # re-login banner; a 302 would surface as a CORS/network error.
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
    # This regex location must repeat auth_request because it does not inherit
    # directives from `location /`. No error_page redirect: an expired session
    # must return 401 to the EventSource/probe.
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
    # the Go binary checks X-Ext-Token if EXT_TOKEN is configured.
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
  inherit `auth_request` from `location /` or `location /api/`.
- `location /api/` and the SSE location deliberately have no
  `error_page 401 403 =302`. An expired session must return `401` to API calls;
  a cross-origin `302` becomes an opaque redirect/CORS error in the browser. HTML
  navigation still redirects from `location /`.
- `EventSource` cannot read the `401` status; after repeated SSE failures the UI
  probes `GET /api/queues/{q}` and shows the re-login banner if that returns `401`
  or an opaque redirect.
- Keep `location /api/` a plain prefix (no `^~`), otherwise the SSE regex location
  is skipped. The SSE regex location needs its own `auth_request` block; do not
  merge it into `location /api/` without repeating the auth directives.
- `X-Ext-Token` is passed through explicitly. The Go service compares it in
  constant time; missing/wrong token returns `401` JSON.
- The extension sends `credentials: "omit"` and `redirect: "manual"`. It does not
  depend on the Tinyauth cookie. If the proxy redirects or returns 401/403, the
  extension shows `AUTH`; this means the `/api/ext/` location is misconfigured or
  the token is wrong.
- Nginx does support `auth_request off;`. This example keeps auth per-location for
  clarity; if you move `auth_request` to `server` level, add `auth_request off;` to
  `/api/ext/` (and to `/healthz`).
- All POST requests to `/api/ext/` must use `Content-Type: application/json`. This
  blocks the simplest cross-site `text/plain` write even when the token is empty.
- The server-level `Referrer-Policy` header is inherited only while no location
  defines its own `add_header`. If you enable the commented CSP per-location,
  repeat `Referrer-Policy` there (or use an `include` snippet).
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
- Tinyauth sets `SameSite=Lax`; this is fine for the web UI because all its requests
  are same-origin. The extension does not use this cookie.
- Tinyauth v5 returns the redirect target in `X-Tinyauth-Location`; the Nginx
  `auth_request_set`/`error_page` pair above uses it.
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
  `/etc/ytqueue/ext-token`, or the sops-nix/agenix path), or leave empty if the
  server has no token. The server trims a trailing newline.
- Click “Загрузить очереди”; `GET /api/ext/queues` should return the queue list.

If the extension shows `AUTH`:

1. Check that `/api/ext/` in Nginx has no `auth_request` (or has
   `auth_request off;` if auth is set at server level).
2. Check that the request reaches the Go service (Nginx access log, service log).
3. Check the token matches exactly; the server trims a trailing newline.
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

The SQLite database is `/var/lib/ytqueue/ytqueue.db`. Back up the database and
its WAL/SHM files together, or stop the service and copy the database:

```bash
systemctl stop ytqueue
install -m 600 /var/lib/ytqueue/ytqueue.db /var/backups/ytqueue-$(date +%F).db
systemctl start ytqueue
```

Do not copy only the main file while the service is writing; WAL changes may be
lost. A simple online backup via `sqlite3 /var/lib/ytqueue/ytqueue.db ".backup
'/var/backups/ytqueue.db'"` is also acceptable.
