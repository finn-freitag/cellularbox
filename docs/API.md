# CellularBox API & Protocol Reference

OpenAPI 3.1 specification: [`docs/openapi.yaml`](openapi.yaml) (also served live at `GET /api/openapi.yaml`).

## Authentication

CellularBox separates credentials into three distinct scopes:

| Scope | Token Prefix | Header | Purpose |
|---|---|---|---|
| **Web UI Session** | `cb_ses_...` | `Cookie: cb_session=...` + `X-Requested-With: CellularBox` | Interactive browser dashboard (`/api/ui/*`) |
| **Application API Key** | `cb_key_...` | `Authorization: Bearer cb_key_...` or `X-API-Key: cb_key_...` | Programmatic SMS/MMS sending, polling, and balance inspection (`/api/v1/*`) |
| **Phone Access Token** | `cb_pat_...` | `Authorization: Bearer cb_pat_...` | Android 6.0+ mobile app WebSocket & MMS media channel (`/api/phone/*`) |

All tokens are hashed with SHA-256 at rest; user passwords use Argon2id.

---

## Application REST API (`/api/v1`)

### 1. Send an SMS (`POST /api/v1/messages/send`)

```sh
curl -X POST https://sms.example.com/api/v1/messages/send \
  -H "Authorization: Bearer cb_key_YOUR_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "to": "+491701234567",
    "body": "Server backup completed.",
    "wait": true
  }'
```

Optional routing fields:
- `"phone_id": "phn_..."` — target a specific connected phone.
- `"from": "+491519876543"` — select the connected phone with that phone number.
- `"wait": true` — block up to 25 seconds until the phone's cellular radio confirms `"sent"` or `"failed"`.
- `"require_online": true` — return `409 Conflict` immediately if the target phone is offline instead of queuing for reconnect.

### 2. Send an MMS (`POST /api/v1/messages/send`)

Supports either **multipart upload** or **JSON with base64 attachments**:

```sh
# Option A: multipart/form-data
curl -X POST https://sms.example.com/api/v1/messages/send \
  -H "Authorization: Bearer cb_key_YOUR_KEY" \
  -F "to=+491701234567" \
  -F "subject=Doorbell Snapshot" \
  -F "body=Visitor at front door" \
  -F "attachments=@doorbell.jpg"
```

```sh
# Option B: application/json
curl -X POST https://sms.example.com/api/v1/messages/send \
  -H "Authorization: Bearer cb_key_YOUR_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "to": "+491701234567",
    "type": "mms",
    "subject": "Doorbell Snapshot",
    "body": "Visitor at front door",
    "attachments": [
      {
        "filename": "doorbell.jpg",
        "content_type": "image/jpeg",
        "data_base64": "/9j/4AAQSkZJRgABAQ..."
      }
    ]
  }'
```

### 3. Fetch Latest Incoming SMS & MMS (`GET /api/v1/messages/incoming`)

Only returns incoming messages permitted by the API key's **Receive Permission** (`all` or matching `allowlist` numbers / alphanumeric sender IDs) and **Phone Scope**:

```sh
curl "https://sms.example.com/api/v1/messages/incoming?limit=25&since_seq=0" \
  -H "Authorization: Bearer cb_key_YOUR_KEY"
```

Query parameters:
- `limit` (`1..200`, default `50`)
- `since_seq` — monotonically increasing integer `seq` cursor for lossless incremental polling
- `since` — RFC 3339 timestamp filter
- `from` — filter by sender phone number or sender ID
- `phone_id` — filter by receiving phone ID
- `type` — `sms` or `mms`

### 4. Download an MMS Attachment (`GET /api/v1/messages/{id}/attachments/{attId}`)

```sh
curl -L -o attachment.jpg \
  -H "Authorization: Bearer cb_key_YOUR_KEY" \
  "https://sms.example.com/api/v1/messages/msg_123/attachments/att_456"
```

### 5. List Phones & SIM Prepaid Balance (`GET /api/v1/phones`)

Returns connected phones visible to the API key, including `online`, `phone_number`, `battery_pct`, `balance_amount`, `balance_currency`, `balance_raw`, and `balance_low` (balance is below the phone's `balance_alert_threshold`).

### 6. Refresh SIM Balance via USSD (`POST /api/v1/phones/{id}/ussd`)

Requires `allow_ussd: true` on the API key. Runs the phone's configured USSD code (e.g. `*100#`) and returns the parsed balance and raw carrier response.

---

## Incoming Webhooks

When an SMS or MMS arrives, CellularBox sends an HTTP `POST` request to every matching enabled webhook:

### Headers
- `Content-Type: application/json`
- `X-CellularBox-Event`: `sms.received` | `mms.received` | `balance.low` | `webhook.test`
- `X-CellularBox-Delivery`: `whd_...`
- `X-CellularBox-Timestamp`: Unix epoch seconds
- `X-CellularBox-Signature`: `sha256=<hex>` — HMAC-SHA256 using the webhook's secret over `<timestamp>.<raw_request_body>`

### Example Payload
```json
{
  "event": "sms.received",
  "timestamp": "2026-12-12T22:30:00Z",
  "phone": {
    "id": "phn_8f1a2b3c4d5e",
    "name": "Nexus 5X",
    "phone_number": "+4915199988877"
  },
  "message": {
    "id": "msg_0192837465",
    "type": "sms",
    "direction": "inbound",
    "from": "+491701234567",
    "to": "+4915199988877",
    "body": "Verification code: 482910",
    "created_at": "2026-12-12T22:29:59.812Z"
  }
}
```

### Low-Balance Event (`balance.low`)

Sent to webhooks subscribed to `balance.low` when a USSD balance check finds less than the phone's alert amount (**Phones → Settings → Low-Balance Alert**). It fires once per drop and is re-armed when a later check finds the balance at or above that amount. The webhook's sender filter does not apply.

```json
{
  "event": "balance.low",
  "timestamp": "2026-12-22T09:00:05Z",
  "phone": {
    "id": "phn_8f1a2b3c4d5e",
    "name": "Nexus 5X",
    "phone_number": "+4915199988877"
  },
  "balance": {
    "amount": "4.20",
    "currency": "EUR",
    "threshold": "5.00",
    "raw": "Ihr Guthaben beträgt 4,20 EUR.",
    "updated_at": "2026-12-22T09:00:04.512Z"
  }
}
```

Failed deliveries (network timeouts, `429`, `5xx`) are automatically retried with exponential backoff.

---

## Phone Gateway WebSocket Protocol (`/api/phone/ws`)

The Android 6.0+ app connects outbound to `wss://<host>/api/phone/ws` with `Authorization: Bearer cb_pat_...`:

- **Phone → Dashboard**:
  - `hello`: reports SIM `phone_number`, `carrier`, `device_model`, `android_version`, `sim_slot`, `battery_pct`, `signal_dbm`, `capabilities` (`["sms","mms","ussd"]`).
  - `heartbeat`: periodic battery & cell signal telemetry.
  - `sms_received`: incoming SMS (`uid`, `from`, `to`, `body`, `parts_count`), stored in the phone's local SQLite queue until acknowledged by `ack`.
  - `message_status`: radio delivery updates (`sent`, `delivered`, `failed`, `error`).
  - `ussd_result`: carrier USSD response text for prepaid balance extraction.
- **Dashboard → Phone**:
  - `welcome` / `hello_ack`: confirms pairing and effective phone number.
  - `ack`: confirms persistent storage of `sms_received` (`uid`).
  - `send_sms`: dispatches single-part or multi-part SMS.
  - `send_mms`: dispatches MMS; phone streams binary attachments over `GET /api/phone/media/{attId}`, encodes an OMA MMS 1.2 `M-Send.req` PDU, and transmits via `SmsManager.sendMultimediaMessage`.
  - `run_ussd`: executes USSD balance code (`TelephonyManager.sendUssdRequest` on Android 8.0+, or `ACTION_CALL` + `UssdAccessibilityService` popup capture on Android 6.0–7.1).
