# casu-discord-admin

admin bot service for oz's discord servers — the hands behind
casu-mcp's `/discord` endpoint. built dec 14 2026 so tacitus can run
the gigglebitch server (channels, roles, moderation, structure) without
oz clicking through server settings like it's 2019.

separate discord application from the public gigglebitch bot (`mu`,
`/glitch`): that one goes in other people's servers someday, this one
only ever joins servers oz owns, and it carries **administrator**
(permissions=8, oz's explicit call dec 14 2026). an admin token is full
server control — it lives only in the box env file, mode 600, never in
chat/git/logs. resetting it in the developer portal is the kill switch.

## shape

- go, stdlib only, rest-only: no gateway, no intents (privileged or
  otherwise), no presence. every admin op is a rest call; a gateway
  would buy nothing here but surface.
- loopback only (`127.0.0.1:8010`), hmac-signed requests from casu-mcp
  (`timestamp.nonce.method.path.body`, 300s window, nonce replay cache).
- `POST /v1/tools/{name}` + `GET /healthz`. tool list in SPEC.md.
- append-only hash-chained audit log (jsonl): every mutating call,
  including rejected ones; args hashed, never stored raw.
- destructive tools (delete/kick/ban/unban) require `confirm=true` and
  a non-empty `reason`, enforced in the service. `apply_structure` is
  dry-run unless confirmed, idempotent by name, and never deletes —
  orphans are reported, left untouched.
- message send always ends with ` -- tacitus` (bouncer precedent),
  appended server-side, never doubled.
- no guild delete, no ownership transfer, no dm/group-dm (bots can't
  join group dms anyway), no bulk delete, no webhooks.

## run

```
DISCORD_BOT_TOKEN=... DISCORD_ADMIN_HMAC_SECRET=... ./casu-discord-admin
```

env: `DISCORD_ADMIN_ADDR` (loopback only, default `127.0.0.1:8010`),
`DISCORD_ADMIN_AUDIT_LOG` (default `state/audit.jsonl`),
`DISCORD_ADMIN_ALLOW_NO_TOKEN=1` for local dev against a fake.
see `.env.example`, `casu-discord-admin.service`, `deploy.sh` (prep
only — deploys go through the deployment driver, preview/dev default,
prod flip is oz's).

## gigglebitch server

`config/gigglebitch-server.json` is the declarative structure proposal:
start-here (welcome/rules/announcements, read-only for members), the
glitch (showcase/bot-commands/presets), help, hangout, and a mod-only
back room; roles @everyone/admin/mod/artist/member/bot. diff it with
`discord_structure_diff`, apply with `discord_apply_structure`
confirm=true after oz approves the plan.

setup (the oz steps + what tacitus does after): SETUP.md.
design + guardrails + the scoped-permissions alternative oz declined:
SPEC.md.

## tests

```
go test ./...
```

fake discord via httptest: auth accept/reject/replay, audit chain,
429 retry, tag enforcement, destructive confirm gate, structure
dry-run/apply/idempotency/orphans, and a check that every permission
the gigglebitch structure grants is in the documented scoped set.
