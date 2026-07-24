# Pure Go WhatsApp Lead Tracker

Single binary: WhatsApp (whatsmeow QR) → Minimax extract → Google Sheets upsert with auto-growing columns.

## Prerequisites

1. **Go 1.22+** (CGO enabled for SQLite)
2. **Minimax API key** — [Account → API Keys](https://platform.minimax.io/user-center/basic-information/interface-key)
3. **Google Sheet + service account**
   - Create a GCP project, enable **Google Sheets API**
   - Create a service account → download JSON key
   - Create a spreadsheet (tab name default: `Leads`)
   - Share the spreadsheet with the service account email (Editor)
4. **WhatsApp** on your phone (Linked Devices)

## Setup

```bash
cp .env.example .env
# edit .env with your keys / sheet id / credentials path

mkdir -p credentials data
# place service-account JSON at the path in GOOGLE_APPLICATION_CREDENTIALS

go mod tidy
go run ./cmd/leadtracker
```

First run prints a QR code. On your phone: **WhatsApp → Settings → Linked devices → Link a device**.

Later runs reconnect from `data/whatsmeow.db` without scanning again.

## Behavior

- Listens for **private chat** text + captions (skips groups, status, your own messages)
- Captures **Click-to-WhatsApp / Instagram ad** referral metadata when WhatsApp sends it
- Debounces messages from the same number (~4s) then:
  1. Sends phone, WhatsApp name, messages, and ad context to Minimax
  2. AI arranges a spreadsheet row: lead fields + `source_type` / `ad_set` / Instagram post id / interest / country / language / …
  3. Upserts by **phone**; any new AI keys become new sheet columns automatically

Seed headers include attribution columns (`source_type`, `ad_set`, `ad_title`, `ad_id`, `instagram_post_id`, …). Extra keys from the model still auto-create columns.

## Build

```bash
go build -o leadtracker ./cmd/leadtracker
./leadtracker
```

## Notes

- Unofficial WhatsApp clients can break or risk account limits — personal tooling only, not bulk messaging.
- Keep `.env` and service-account JSON out of git.
