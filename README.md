# casu-discord-admin

a Discord admin bot service for oz's own Discord servers. it holds the
bot token and exposes the server-administration actions — channels,
roles, moderation, structure, messages — as tools that other parts of
oz's setup can call, so server upkeep happens through an API instead of
by clicking through Discord's server settings.

it is a separate Discord application from the public-facing gigglebitch
bot: this one only ever joins servers oz owns, and it carries Discord's
administrator permission, which is full server control. the token lives
only in a mode-600 env file on the server; resetting it in Discord's
developer portal is the kill switch.

## what it does

- **admin tools**: a large tool surface over Discord's REST API — guild
  and bot-profile edits, channels/categories, roles, reactions, bulk
  delete, webhooks (their tokens are stored service-side and redacted
  from responses), emojis/stickers, scheduled events, automod, DMs,
  slash-command registration, and more. the full list is in
  [SPEC.md](SPEC.md), and `GET /healthz` reports the live tool names.
- **safety gates, enforced in the service**: destructive tools require
  `confirm=true` plus a non-empty `reason`. `apply_structure` (which
  makes a server match a declarative layout file) is dry-run unless
  confirmed, is idempotent by name, and never deletes. there is no
  guild-delete and no ownership-transfer tool at all.
- **audit log**: append-only, hash-chained JSONL. every mutating call is
  recorded, including rejected ones; arguments are hashed, never stored
  raw.
- **control surface**: `/tacitus` slash subcommands and a private
  `/config` thread inside Discord for keyword configuration, an "ask"
  lane that escalates a question to tacitus (oz's AI agent) and posts
  the reply back in-thread, and a chat layer where an LLM may only
  *propose* keyword commands — a human confirms before anything runs.
  see [CONTROL-SPEC.md](CONTROL-SPEC.md).
- **event listening**: a gateway websocket listener (hand-rolled
  RFC 6455 client, no dependencies) gives instant replies in the config
  thread, with a REST poller as fallback. `GATEWAY=off` disables it.

## how it works

a single Go program, standard library only (zero Go dependencies). it
binds to loopback only (`127.0.0.1:8023` by default) and is not directly
reachable from the internet. its one caller is **casu-mcp**, the shared
API/MCP server for oz's projects, which reaches it over loopback with
HMAC-signed requests (timestamp + nonce + method + path + body, a
300-second window, and a nonce replay cache). the one exception is
`POST /interactions`, Discord's slash-command webhook, which is exposed
through the reverse proxy and verified with Discord's ed25519 signature
plus a guild allowlist and role checks.

```
caller (casu-mcp) --HMAC-signed HTTP, loopback--> casu-discord-admin --REST--> Discord
Discord           --signed interactions webhook-> casu-discord-admin
Discord gateway   --websocket events------------> casu-discord-admin
```

## structure

```
main.go                  entry point, http routes, healthz
tools.go, tools_extra.go the admin tool implementations
discord.go, gateway.go   Discord REST client + gateway websocket
auth.go, audit.go        HMAC request signing, hash-chained audit log
control.go, chat.go,
  ask.go, interactions.go  slash commands, config thread, ask/chat lanes
structure.go             declarative server-layout diff/apply
config/casuconsulto-server.json  the casuconsulto.click server layout
cmd/token-decrypt/       helper for the encrypted token handover
tools/                   token-handover page, mirror/page sync scripts
SPEC.md                  tool list and guardrails
CONTROL-SPEC.md          control-surface design
SETUP.md                 creating the Discord app and inviting the bot
```

## run / test

requires Go 1.23+. configuration is by environment variable; see
`.env.example` for the full list. the two required ones are the bot
token and the HMAC secret shared with casu-mcp:

```
DISCORD_BOT_TOKEN=...        # from the Discord developer portal
DISCORD_ADMIN_HMAC_SECRET=... # shared with casu-mcp
go run .
```

optional: `DISCORD_ADMIN_ADDR` (loopback only, default
`127.0.0.1:8023`), `DISCORD_ADMIN_AUDIT_LOG` (default
`state/audit.jsonl`), plus the ask/chat lane settings in `.env.example`.
`DISCORD_ADMIN_ALLOW_NO_TOKEN=1` starts it without a bot token for
local poking at the tool surface. `casu-discord-admin.service` is the
systemd unit used in production; `deploy.sh` only prepares the server —
actual deploys go through the org's deployment driver.

tests use a fake Discord via `httptest` (auth accept/reject/replay,
audit chain, destructive-confirm gate, structure dry-run/apply, webhook
token redaction, and more):

```
go test ./...
```

## the casuconsulto.click server

`config/casuconsulto-server.json` declaratively describes oz's public
server (categories, channels, roles). diff it against the live server
with the `discord_structure_diff` tool and apply with
`discord_apply_structure` after reviewing the plan. public invite:
https://discord.gg/TFdzW63e84

## status / notes

personal infrastructure for one person's servers, not a public bot
framework. message sends carry no signature tag: posts from the bot
account are tacitus's own voice as an agent.

- [SETUP.md](SETUP.md) — creating the Discord application, inviting the
  bot, handing over the token
- [SPEC.md](SPEC.md) — design, guardrails, and the tool inventory
- [docs/history.md](docs/history.md) — history moved out of this readme
