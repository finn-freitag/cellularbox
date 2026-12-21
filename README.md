# CellularBox

**Turn spare Android 6.0+ phones into a self-hosted SMS, MMS, and SIM prepaid balance API.**
CellularBox pairs a single-container **web dashboard** on your VPS with a lightweight native **Android app** supporting **Android 6.0 Marshmallow (API 23) and newer**. Connect as many phones as you want, issue scoped API keys with per-number send/receive rules, stream incoming SMS/MMS to webhooks, and monitor prepaid SIM credit via USSD.

- **Runs on real Android 6.0+ hardware (`minSdk 23`)**: native Kotlin foreground service, bundled Let's Encrypt `ISRG Root X1` & `X2` trust anchors (so modern HTTPS/WSS works on 2015 Android 6.0 phones), Doze battery exemption helper, offline SQLite message queue, dual-SIM selector, and APK Signature Scheme v1 + v2.
- **SMS & MMS end-to-end**: single-part and multi-part UTF-8 SMS with `sent` / `delivered` tracking, plus binary OMA MMS 1.2 PDU encoding (`SmsManager.sendMultimediaMessage`) and incoming MMS media extraction.
- **Granular Application API Keys**: configure each key independently to send to **no numbers**, **specific numbers / prefixes** (`+49170*`), or **every number**, and to receive from **no senders**, **specific numbers / alphanumeric sender IDs** (`GitHub`, `DHL*`), or **any sender**.
- **Polling + Signed Webhooks**: fetch latest incoming messages via `GET /api/v1/messages/incoming` (cursor-based `since_seq`) or push real-time `sms.received` / `mms.received` events signed with `X-CellularBox-Signature` (HMAC-SHA256) and automatic retries.
- **SIM Prepaid Balance via USSD**: configure each phone's carrier USSD code (e.g. `*100#` or `*101#`), optional custom regex, and periodic refresh schedule. Uses silent `sendUssdRequest` on Android 8.0+ and `ACTION_CALL` + built-in Accessibility dialog reader on Android 6.0–7.1.
- **Low-Balance Alert**: get notified once when a phone's prepaid balance falls below an amount you set, via SMS, a `balance.low` webhook, and a dashboard badge. Re-arms automatically after a top-up.
- **Scheduled SIM Life-Sign SMS**: prevent carriers from deactivating idle prepaid SIM cards by scheduling an automatic keep-alive SMS individually per phone (default every 6 months / 180 days, optionally resetting automatically whenever regular outgoing SMS/MMS are sent, with automatic retry on failure and a manual **Send Now** button).
- **Single self-contained container**: static Go binary + embedded React UI + pure-Go SQLite (`WAL` mode) in a non-root `distroless` image (`linux/amd64` and `linux/arm64`).

## Architecture

```mermaid
flowchart LR
    subgraph apps[Your Applications]
        cli[Scripts / Services]
        hook[Webhook Consumer]
        browser[Web Browser]
    end

    subgraph vps[VPS — Docker Container]
        proxy[Reverse Proxy<br/>Caddy / Nginx]
        cb[CellularBox Dashboard<br/>Web UI · /api/v1 · /api/phone/ws<br/>SQLite + Media Store]
    end

    subgraph fleet[Connected Android 6.0+ Phones]
        p1[Phone A — SIM 1<br/>Outbound WSS]
        p2[Phone B — SIM 2<br/>Outbound WSS]
    end

    cli -- "HTTPS + Bearer cb_key_..." --> proxy
    browser -- "HTTPS + Session" --> proxy
    cb -- "Signed POST (HMAC-SHA256)" --> hook
    proxy --> cb
    p1 -- "WSS + Bearer cb_pat_...<br/>(phone dials out)" --> proxy
    p2 -- "WSS + Bearer cb_pat_..." --> proxy
```

Phones always dial **out** to the dashboard over standard HTTPS/WebSocket (`:443`), so phones behind carrier CGNAT or home Wi-Fi require zero port forwarding.

API & Protocol Reference: [docs/API.md](docs/API.md) · OpenAPI 3.1 Spec: [docs/openapi.yaml](docs/openapi.yaml)

## Quickstart (VPS with Docker Compose)

```sh
git clone https://github.com/finn-freitag/cellularbox && cd cellularbox
cp .env.example .env
# Edit CELLULARBOX_PUBLIC_URL=https://sms.example.com in .env
docker compose up -d
```

Point Caddy (see [deploy/Caddyfile.example](deploy/Caddyfile.example)) or Nginx at `127.0.0.1:8080`, then open `https://sms.example.com`:

1. **Create Admin Account**: On first visit, the login page prompts you to create the initial administrator account (public signup is disabled by default and can be toggled under **Settings**).
2. **Generate a Phone Access Token**: Open **Phones & SIMs → New Phone Token**, optionally set your carrier's prepaid USSD code (e.g. `*100#`), and copy the `cb_pat_...` token.
3. **Install the Android App**: Download `CellularBox-*.apk` from [GitHub Releases](../../releases), install it on your Android 6.0+ phone, grant SMS/MMS/Phone permissions, disable Doze battery optimization, and enter your Dashboard URL + Phone Access Token.
4. **Create an Application API Key**: Open **API Keys → New API Key**, select allowed send/receive numbers, and start sending and receiving SMS/MMS.

## Example API Usage

```sh
# Send an SMS
curl -X POST https://sms.example.com/api/v1/messages/send \
  -H "Authorization: Bearer cb_key_YOUR_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"to": "+491701234567", "body": "Hello from CellularBox!", "wait": true}'

# Send an MMS with image attachment
curl -X POST https://sms.example.com/api/v1/messages/send \
  -H "Authorization: Bearer cb_key_YOUR_API_KEY" \
  -F "to=+491701234567" \
  -F "subject=Camera Alert" \
  -F "body=Snapshot attached" \
  -F "attachments=@snapshot.jpg"

# Fetch latest incoming SMS & MMS
curl "https://sms.example.com/api/v1/messages/incoming?limit=20&since_seq=0" \
  -H "Authorization: Bearer cb_key_YOUR_API_KEY"
```

## Configuration

| Environment Variable | Default | Description |
|---|---|---|
| `CELLULARBOX_LISTEN` | `:8080` | HTTP listen address inside container |
| `CELLULARBOX_DATA_DIR` | `/data` | Persistent directory for `cellularbox.db` and `media/` |
| `CELLULARBOX_PUBLIC_URL` | *(empty)* | External base URL (e.g. `https://sms.example.com`) |
| `CELLULARBOX_TRUST_PROXY` | `false` (`true` in compose) | Trust `X-Forwarded-For` / `X-Forwarded-Proto` headers (only enable behind a reverse proxy; the right-most `X-Forwarded-For` entry is used) |
| `CELLULARBOX_WEBHOOK_ALLOW_PRIVATE` | `false` | Allow webhook URLs that resolve to loopback/LAN/private addresses. Off by default to prevent SSRF; enable only if every user of the instance is trusted (e.g. webhooks to a LAN n8n/Home Assistant) |
| `CELLULARBOX_MAX_ATTACHMENT_MB` | `15` | Maximum MMS attachment size (`1..100` MB) |
| `CELLULARBOX_ALLOW_REGISTRATION` | *(unset)* | Optional boot override (`true`/`false`) for public signup |
| `CELLULARBOX_ADMIN_EMAIL` | *(empty)* | Optional non-interactive bootstrap admin email |
| `CELLULARBOX_ADMIN_PASSWORD` | *(empty)* | Optional non-interactive bootstrap admin password (min 8 chars) |

## Development

```sh
make web                  # Build React/Vite UI into internal/webui/dist
make test                 # Run Go unit & end-to-end gateway tests (-race)
make build                # Build standalone ./cellularbox binary
make apk                  # Build Android 6.0+ release APK (android/gradlew)
```

NixOS users can enter a ready shell via `nix-shell`.

## License

[MIT](LICENSE) © Finn Freitag.
