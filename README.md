<p align="center"><img src="docs/logo.svg" width="112" height="112" alt="PartiGo logo"></p>

<h1 align="center">PartiGo</h1>

<p align="center"><strong>Self-hosted event RSVPs, automatic waitlists and potluck sign-ups. One Go binary, one SQLite file.</strong></p>

<p align="center">
  <a href="https://github.com/aarush-ships/partigo/actions/workflows/release.yml"><img alt="Build" src="https://img.shields.io/github/actions/workflow/status/aarush-ships/partigo/release.yml?branch=main&color=1D4ED8&style=flat-square&label=build"></a>
  <a href="https://github.com/aarush-ships/partigo/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/aarush-ships/partigo?color=1D4ED8&style=flat-square&label=release"></a>
  <a href="https://go.dev/"><img alt="Go" src="https://img.shields.io/badge/go-single%20binary-1D4ED8?style=flat-square"></a>
  <a href="#features"><img alt="SQLite" src="https://img.shields.io/badge/database-SQLite-1D4ED8?style=flat-square"></a>
  <a href="#quick-start"><img alt="Docker" src="https://img.shields.io/badge/docker-ready-1D4ED8?style=flat-square"></a>
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-1D4ED8?style=flat-square"></a>
</p>

<p align="center"><a href="#quick-start">Quick start</a> · <a href="#features">Features</a> · <a href="https://github.com/aarush-ships/partigo/releases/latest">Download</a></p>

---

Single-binary, self-hosted **Event RSVP, Potluck & Party Invite Hub** written in Go + embedded pure-Go SQLite (`modernc.org/sqlite`).

No MongoDB, no PostgreSQL, no Redis, no guest accounts, and no ads. Spin up one binary, share an invite link, track Going / Maybe / Can't Go with automatic waitlist promotion, coordinate potluck dishes, and export `.ics` calendar invites.

## Quick Start

```bash
go mod tidy
go run . -addr :8080 -db partigo.db
```

Or with Docker:

```bash
docker build -t partigo .
docker run -p 8080:8080 -v partigo-data:/data partigo
```

## Features

- **Zero Guest Accounts:** Guests edit RSVPs via browser-stored `edit_token`; hosts manage events via a secret `#host=<token>` link. The token sits in the URL fragment, which browsers never send to the server, and the API only accepts it in the `X-Host-Token` header. Old `?host=` links are moved into the fragment automatically.
- **Automatic Waitlist:** Capacity limits include `+1` headcounts; if a confirmed guest cancels, the next waitlisted party that fits is promoted automatically.
- **Potluck Claim Sheet:** Atomic claim/unclaim prevents double-claiming dishes.
- **Guest Wall & `.ics` Export:** Built-in comment wall and RFC 5545 `.ics` download.
- **Single Static Binary:** Embedded frontend (`go:embed`) + pure-Go SQLite (`CGO_ENABLED=0`).

## License

MIT

<!-- more-from-aarush-ships -->

---

<p align="center">
  Built by <a href="https://github.com/aarush-ships"><strong>Aarush Gupta</strong></a> · <a href="https://github.com/aarush-ships?tab=repositories">See all projects</a>
</p>

<p align="center"><sub><strong>Developer tools:</strong> <a href="https://github.com/aarush-ships/mcpfort">MCP Fort</a> · <a href="https://github.com/aarush-ships/branchaudit">BranchAudit</a> · <a href="https://github.com/aarush-ships/jlc-lint">jlc-lint</a><br><strong>Android apps:</strong> <a href="https://github.com/aarush-ships/monoalarm">MonoAlarm</a> · <a href="https://github.com/aarush-ships/monofocus">MonoFocus</a> · <a href="https://github.com/aarush-ships/MonoSpend">MonoSpend</a> · <a href="https://github.com/aarush-ships/shrinkjet">ShrinkJet</a> · <a href="https://github.com/aarush-ships/SplitSheet">SplitSheet</a></sub></p>

## Rate limiting

State-changing API calls are limited to 60 per minute per client IP. If PartiGo runs behind a reverse proxy that sets `X-Forwarded-For`, start it with `PARTIGO_TRUST_PROXY=1` so the limit applies per visitor instead of to the proxy. PartiGo then keys on the right-most `X-Forwarded-For` entry (the one your proxy appended), so make sure exactly one trusted proxy sits in front of it.

Every response carries a strict `Content-Security-Policy` (no inline scripts or styles, `frame-ancestors 'none'`), plus `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY` and `Referrer-Policy: no-referrer`. Guest-supplied text is length-limited (for example titles 200 characters, comments 2,000, RSVP notes 500).
