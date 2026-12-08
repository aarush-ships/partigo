# PartiGo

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

- **Zero Guest Accounts:** Guests edit RSVPs via browser-stored `edit_token`; hosts manage events via a secret `?host=<token>` URL.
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

<p align="center"><sub><strong>Developer tools:</strong> <a href="https://github.com/aarush-ships/mcpfort">MCP Fort</a> · <a href="https://github.com/aarush-ships/branchaudit">BranchAudit</a> · <a href="https://github.com/aarush-ships/jlc-lint">jlc-lint</a><br><strong>Android apps:</strong> <a href="https://github.com/aarush-ships/monoalarm">MonoAlarm</a> · <a href="https://github.com/aarush-ships/monofocus">MonoFocus</a> · <a href="https://github.com/aarush-ships/MonoSpend">MonoSpend</a> · <a href="https://github.com/aarush-ships/shrinkjet">ShrinkJet</a> · <a href="https://github.com/aarush-ships/Split-sheet">SplitSheet</a> · <a href="https://github.com/aarush-ships/SplitSheet">SplitSheet Ledger</a></sub></p>
