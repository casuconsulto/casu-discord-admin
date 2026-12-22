# history / design notes

material moved out of the README during the newcomer readme pass, preserved
for the design rationale and operational detail it carries. it may use
internal shorthand and dated references; the README is the newcomer-facing
description.

---

# casu-discord-admin

admin bot service for oz's discord servers — the hands behind
casu-mcp's `/discord` endpoint. built dec 14 2026 so tacitus can run
the casuconsulto.click server (channels, roles, moderation, structure) without
oz clicking through server settings like it's 2019.

separate discord application from the public gigglebitch bot (`mu`,
`/glitch`): that one goes in other people's servers someday, this one
only ever joins servers oz owns, and it carries **administrator**
(permissions=8, oz's explicit call dec 14 2026). an admin token is full
server control — it lives only in the box env file, mode 600, never in
chat/git/logs. resetting it in the developer portal is the kill switch.

## shape

- go, stdlib only (zero go deps). admin ops are rest calls; since
  dec 19 2026 a gateway websocket listener (`gateway.go`, hand-rolled
  rfc6455 client) provides the extensible event surface oz asked for:
  handlers register by event type, v1 is config-thread
  MESSAGE_CREATE (instant replies; rest poller is fallback, 120s
  healthy / CONTROL_POLL_SECS down). intents: guilds, members,
  guild messages, reactions, message content — presence enabled in
  portal, deliberately not subscribed. `GATEWAY=off` kill switch.
  new handlers/intents are an oz ask. see CONTROL-SPEC.md.
- loopback only (`127.0.0.1:8023`), hmac-signed requests from casu-mcp
  (`timestamp.nonce.method.path.body`, 300s window, nonce replay cache).
- `POST /v1/tools/{name}` + `GET /healthz`. tool list in SPEC.md.
- append-only hash-chained audit log (jsonl): every mutating call,
  including rejected ones; args hashed, never stored raw.
- 141 tools: comprehensive discord admin surface (oz: "include all of
  the actions that the bot might do") — guild/self edit, reactions,
  bulk delete, webhooks (tokens stored service-side, redacted),
  emojis/stickers, events, automod, dm, command registration, the lot.
  destructive tools require `confirm=true` + non-empty `reason`,
  enforced in the service. `apply_structure` is dry-run unless
  confirmed, idempotent by name, and never deletes.
- no signature tag on message sends: posts from the tacitus account
  are tacitus's own voice as an agent (oz, dec 14 2026).
- no guild delete, no ownership transfer; bots can't join group dms.
- control surface (CONTROL-SPEC.md phase 1, dec 14 2026): keyword
  config core behind `/tacitus` slash subcommands + `/config` private
  thread (gateway-instant, poller fallback). `POST /interactions` is the one public
  route (caddy `api.casuconsulto.click/discord/interactions`),
  ed25519-verified, guild-allowlisted to casuconsulto.click,
  role-gated same-or-higher + owner, destructive verbs confirm-gated,
  audit-logged. hail/feed verbs drive casu-gitlog's loopback hmac
  `/control` flags. needs `DISCORD_PUBLIC_KEY` (oz portal paste) to
  answer real discord pings; 503 fail-closed until then.
- ask lane (CONTROL-SPEC.md phase 2, dec 14 2026): `ask tacitus
  <text>` / `/tacitus ask` escalates to tacitus-the-agent via
  bidipoqo `/submit-machine` (dedicated machine bearer
  `BIDIPOQO_SUBMIT_TOKEN`, copied from the bidipoqo env on the same
  box by deploy.sh — never the ui passcode, no vm bridge needed).
  origin `discord-control`, chain tightened to 3 turns/1800s, one
  open ask per user, 2000-char cap. ack names the job id; a 30s
  poller posts the reply headed `tacitus (agent, via bidipoqo):`
  into the asker's config thread, surfaces needs-blocks in-thread
  once, and posts failures labeled. healthz reports ask lane state.
- dialogue layer (CONTROL-SPEC.md phase 3, dec 14 2026): `chat <text>`
  / `/tacitus chat`, plus `chat on` freeform routing in the config
  thread. parser-first; the llm (openai/gpt-oss-20b on groq by
  default; `model` verb / `/tacitus model` swaps within the
  configured endpoint's live catalog, pick persisted in state,
  env `CHAT_API_BASE`/`CHAT_API_KEY`/`CHAT_MODEL` swaps provider)
  only proposes
  keyword commands, human `confirm` executes through the core.
  grounded on the voice/conduct subset of the agent-onboarding packs
  (fetched + ttl-cached from agent.casuconsulto.click). oz-related
  dialogue is token-gated: `token casu_tok_...` in the private thread
  only (bot deletes the message, memory-only session, hash-only
  verification logs). healthz reports chat state.

## run

```
DISCORD_BOT_TOKEN=<redacted> DISCORD_ADMIN_HMAC_SECRET=<redacted> ./casu-discord-admin
```

env: `DISCORD_ADMIN_ADDR` (loopback only, default `127.0.0.1:8023`),
`DISCORD_ADMIN_AUDIT_LOG` (default `state/audit.jsonl`),
`DISCORD_ADMIN_ALLOW_NO_TOKEN=<redacted>` for local dev against a fake.
see `.env.example`, `casu-discord-admin.service`, `deploy.sh` (prep
only — deploys go through the deployment driver, preview/dev default,
prod flip is oz's).

## casuconsulto.click server

`config/casuconsulto-server.json` is the declarative structure:
start-here, gigglebitch (showcase/bot-commands/presets/support), the
lab, making, hangout, and a mod-only back room; roles
@everyone/admin/mod/artist/member/bot. diff it with
`discord_structure_diff`, apply with `discord_apply_structure`
confirm=true after oz approves the plan.

public invite (permanent, lands in #welcome, created dec 14 2026 on
oz's say-so; placed in the hub + gigglebitch footers, no announcement
campaign): https://discord.gg/TFdzW63e84

setup (the oz steps + what tacitus does after): SETUP.md.
design + guardrails + the scoped-permissions alternative oz declined:
SPEC.md.

## tests

```
go test ./...
```

fake discord via httptest: auth accept/reject/replay, audit chain,
429 retry, no-tag send path, destructive confirm gate, structure
dry-run/apply/idempotency/orphans, guild/self edit image validation,
endpoint-table tiers + call shapes, webhook token redaction/store,
attachment multipart, token-decrypt roundtrip, and a check that every
permission the structure grants is in the documented scoped set.
