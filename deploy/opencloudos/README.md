# OpenCloudOS native deployment

The frontend and backend are deployed separately without Docker:

- Nginx serves the React production files from `/var/www/relay`.
- systemd runs the Go binary at `/opt/relay/relay` on `127.0.0.1:12568`.
- Nginx proxies website management requests and the dedicated API hostname to
  the Go process, so the browser still uses same-origin sessions without CORS.

## 1. DNS and ports

Point both `ai.yshxk.com` and `api.xiaosaturn.com` directly to the server's
public IPv4 address. Open TCP 22, 80, and 443 in the cloud security group. Do
not expose port 12568, PostgreSQL, or Redis to the public internet.

## 2. Install host packages

```bash
sudo yum install -y nginx rsync python3 python3-devel augeas-devel gcc
sudo systemctl enable --now nginx
```

If SELinux is enforcing, allow Nginx to connect to the loopback backend:

```bash
sudo setsebool -P httpd_can_network_connect 1
```

Create a non-login service account and deployment directories:

```bash
sudo useradd --system --home-dir /opt/relay --shell /sbin/nologin relay
sudo install -d -m 755 /opt/relay /var/www/relay
```

## 3. Build the two artifacts

Build on a development machine so the server does not need Node.js, pnpm, or
the Go toolchain. Replace `amd64` with `arm64` if `uname -m` on the server is
`aarch64`.

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web run build
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o relay-linux ./cmd/server
```

Upload `web/dist/` to `/var/www/relay/` and `relay-linux` to
`/opt/relay/relay`. The frontend files should be world-readable; the backend
binary should be owned by root and executable by the `relay` service account.
Do not upload the local `.env` file.

## 4. Configure and start the backend

Copy `relay.env.example` to `/opt/relay/relay.env`, replace every placeholder,
then restrict it to root:

```bash
sudo install -o root -g root -m 600 deploy/opencloudos/relay.env.example /opt/relay/relay.env
sudo install -o root -g root -m 755 relay-linux /opt/relay/relay
sudo install -m 644 deploy/opencloudos/relay.service.example /etc/systemd/system/relay.service
sudo systemctl daemon-reload
sudo systemctl enable --now relay
curl --fail http://127.0.0.1:12568/healthz
```

The backend runs database migrations during startup. Never leave
`BOOTSTRAP_*` variables in production after the administrator exists. Back up
`APP_ENCRYPTION_KEY`; changing or losing it makes stored channel and Relay API
keys undecryptable.

`IMAGE_REQUEST_TIMEOUT=5m` applies to the upstream image generation or editing
request. After the upstream returns, Relay gives image download, resizing, and
COS publishing a separate 3-minute budget. This prevents an upstream response
arriving at the end of the five-minute generation window from being rejected
because the publishing context has already expired. Keep the Nginx/browser
deadline above eight minutes so clients receive the backend's structured
response.

Responses requests may include the client-side `max_tool_calls` field for image
generation. Relay uses it for reservation and billing limits, but removes the
top-level field before forwarding to upstreams that reject it. Completed
Responses image-generation results are converted to PNG. The returned image
item keeps the complete Base64 payload in `result` and also exposes the same
value as `base64` and `image_base64` with `mime_type: "image/png"`. If an
upstream only sends a status such as `image rendered inline` with
`base64: null` and no image bytes or URL, Relay returns `image_response_invalid`;
it cannot reconstruct bytes that the upstream did not send. COS remains an optional
browser convenience through `url`; Relay does not return `attachment://`
references, Markdown image links, or local file paths.
Codex commonly advertises the `image_generation` tool even for text-only turns.
Relay therefore inspects the current Responses `input` (and `messages` for
compatible clients): explicit image requests such as “生成一张商品主图”
automatically receive `tool_choice={"type":"image_generation"}` and an
`image_generation` tool with `action:"generate"` upstream. If the client
omits `tools` and expects the upstream Codex adapter to add it, Relay injects
the image tool itself. This avoids a Codex/adapter deciding to answer with text
while an image tool is advertised. Ordinary text turns remain `auto` and do
not reserve image budget. An explicit non-auto `tool_choice` from the client
is preserved.
The direct image endpoints return PNG Base64 in `data[].b64_json`,
`data[].base64`, and `data[].image_base64`, with `data[].mime_type` set to
`image/png`. When COS is
enabled they may additionally include a public `data[].url`, and they normalize
the `size` field to the actual requested output dimensions.

`RESERVATION_OUTPUT_TOKEN_CAP=16384` limits only the output-token amount used
for preauthorization; it does not rewrite the client's `max_output_tokens`
sent upstream. Final billing still uses the upstream usage. The value accepts
`1024`–`128000` and defaults to `16384`. If actual usage exceeds the reserved
amount and the wallet cannot cover the difference, the request is held for
manual reconciliation.

When Redis is configured, concurrency is shared across all Relay instances:
`GLOBAL_CONCURRENCY_LIMIT` defaults to `60` and
`PER_USER_CONCURRENCY_LIMIT` defaults to `4`. Enabled OpenAI channels are
probed every 30 seconds; health changes are written to the service log and
shown in the administrator channel page. Administrators can safely replay a
failed JSON request with a complete, non-redacted body from the call-log detail
page. Uploads, Base64 payloads and truncated bodies are refused.

Production startup also requires the Tencent Cloud COS variables in
`relay.env`. Grant the key only the target bucket permissions it needs (at
minimum `PutObject`). Configure the COS bucket or CDN response headers to allow
`GET` and `HEAD` from the website origin, including `https://xiaosaturn.com`;
otherwise CDN images cannot be safely drawn into the Content Studio export
canvas. The application returns the configured `COS_PUBLIC_BASE_URL` in
`data[].url` after each image upload succeeds; the response still retains the
complete PNG Base64 fields for clients that cannot consume URLs.

If an upstream provider runs on another private machine, add its exact private
CIDR to `relay.env`, for example
`ALLOW_PRIVATE_UPSTREAM_CIDRS=10.7.4.3/32`, and restart the `relay` service. The
allowlist accepts explicitly listed unicast CIDRs (including custom routed
internal ranges such as `11.x` or `12.x`) and rejects overly broad or reserved
ranges; do not use `0.0.0.0/0`. Because non-RFC1918 ranges cannot be identified
as private automatically, list exact `/32` addresses whenever possible. Use
`ALLOW_LOOPBACK_UPSTREAM=true` only for an upstream on the same host at
`127.0.0.1` or `::1`.

## 5. Deploy the frontend and initial Nginx configuration

```bash
sudo rsync -a web/dist/ /var/www/relay/
sudo find /var/www/relay -type d -exec chmod 755 {} +
sudo find /var/www/relay -type f -exec chmod 644 {} +
sudo install -m 644 deploy/opencloudos/relay-http.conf.example /etc/nginx/conf.d/relay.conf
sudo nginx -t
sudo systemctl reload nginx
```

## 6. Obtain a TLS certificate

Install Certbot in its own Python environment:

```bash
sudo python3 -m venv /opt/certbot
sudo /opt/certbot/bin/pip install --upgrade pip
sudo /opt/certbot/bin/pip install certbot certbot-nginx
sudo ln -s /opt/certbot/bin/certbot /usr/local/bin/certbot
sudo certbot certonly --nginx -d ai.yshxk.com -d api.xiaosaturn.com
```

Replace the temporary configuration with the TLS configuration:

```bash
sudo install -m 644 deploy/opencloudos/relay-tls.conf.example /etc/nginx/conf.d/relay.conf
sudo nginx -t
sudo systemctl reload nginx
```

Set up automatic renewal with an Nginx reload after renewal:

```bash
echo "0 0,12 * * * root /opt/certbot/bin/python -c 'import random; import time; time.sleep(random.random() * 3600)' && /usr/local/bin/certbot renew -q --deploy-hook 'systemctl reload nginx'" | sudo tee -a /etc/crontab >/dev/null
sudo certbot renew --dry-run
```

## 7. Verify

```bash
curl --fail https://api.xiaosaturn.com/healthz
curl --head https://ai.yshxk.com/
curl --include https://ai.yshxk.com/v1/models
curl --include https://api.xiaosaturn.com/
```

The last two requests should return `404`. Test login, an authenticated model
request, and an SSE streaming request before inviting users.

## 8. Updating

Build both artifacts again. Back up the current binary and frontend directory,
replace them, restart `relay`, reload Nginx, and run the health checks. Keep the
previous binary and frontend build until login and API checks pass.
