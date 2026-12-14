# discord admin bot + casu-mcp discord module — spec v0

oz, dec 14 2026 ~01:37 cst: "build the admin bot and mcp tools for it. i am
going to create a discord server for gigglebitch."

status: built dec 14 2026, comprehensive surface landed same day (141
tools). application 1581938477883199589 created by oz, token handed over
via encrypted paste (below) and validated; bot invited with administrator
to the new casuconsulto.click server and oz's other existing server.
structure apply still gated on oz approving the dry-run diff.

## why a separate application

gigglebitch already has a public-facing discord bot (`mu`, `/glitch`,
token on the ec2 box). this admin bot is a **separate discord application
with its own token**, on purpose:

- the public bot is invited into other people's servers someday; the admin
  bot only ever joins servers oz owns. a leak of one token is not a leak
  of both, and revoking one doesn't kill the other.
- admin permissions (manage channels/roles, ban, kick) never ride along
  with the fun bot. least privilege per application, not per hope.
- bots cannot join group dms. dm tools exist (explicit-ask);
  group dms are impossible for bots, by construction.

## architecture

```
muse ──oauth──> casu-mcp /discord (python module, existing chassis)
                    │  hmac-signed http, loopback only
                    ▼
              casu-discord-admin (go, stdlib only, loopback :8023)
                    │  discord rest api v10, bot token from env
                    ▼
                  discord
```

- **go service** (`ozmos343/casu-discord-admin`): holds the bot token
  (env, mode 600 on the box, never in git/chat/logs), exposes
  `POST /v1/tools/{name}` + `GET /healthz` on loopback only. stdlib only —
  no discordgo: every admin operation here is rest, and a gateway
  connection would buy presence and a member cache we don't need at the
  cost of privileged-intent surface. rest-only means **no gateway intents
  at all**, privileged or otherwise. if presence ever matters, that's a
  later, separate decision.
- **casu-mcp module** (`casu_mcp/modules/discord.py`): follows the chassis
  "adding a property" recipe — `build(client=None)`, one line in
  `PROPERTIES`, tests against a fake client, readme table, landing card,
  connector helper + exact-name allowlist on the muse side. the module
  signs requests to the go service; it never sees the discord token.
- **auth between them**: hmac-sha256 over
  `timestamp.nonce.method.path.body`, shared secret in both service envs
  (`DISCORD_ADMIN_HMAC_SECRET`), 300s window, nonce replay cache,
  constant-time compare. loopback binding is the first wall; the signature
  is the second, so another local process can't just curl the admin bot.
- **audit log**: append-only jsonl, hash-chained (each row carries the
  previous row's sha256), one row per mutating call including rejected
  ones: timestamp, tool, args hash, actor, confirm/reason presence,
  result status. never the token, never message bodies (hash only).
  discord's own audit log is also readable via tool.
- **rate limits**: discord 429s honored via `retry_after` (capped,
  bounded retries), `x-ratelimit-*` headers observed; user-agent per
  discord docs. audit-log reason header (`x-audit-log-reason`) set from
  the caller's `reason` where discord supports it.

## tool surface

141 tools (oz dec 14 2026 ~01:52 cst: "include all of the actions that
the bot might do"), mirrored 1:1 in casu-mcp as `discord_*` and in the
connector allowlist; `tools/generate_mirror.py` regenerates the mirror
from the go endpoint table so the surfaces can't drift.

- core: health/whoami/guilds, channels/roles/overwrites, messages,
  threads, invites, members/moderation, audit log, structure diff/apply.
- guild/self edit: server name/description/icon/banner, bot profile
  username/avatar/banner (images base64 in args, data uri built
  server-side, magic-byte + 1mb validation, no url fetching; guild
  banner is boost-gated by discord, rejection surfaces plainly).
- comprehensive (`tools_extra.go`, table-driven): guild
  preview/vanity/widget/welcome/onboarding/templates/integrations/
  voice-regions/leave, bans/prune (count first)/voice edit, pins/
  bulk-delete/crosspost/reactions/polls, thread membership + archived
  lists, channel follow/typing, webhooks, emojis/stickers (multipart),
  scheduled events/stages, automod, soundboard, user/dm, application
  command registration, invite/role get, role reorder, rich/attachment
  message sends.
- tiers: reads free; writes only on oz's explicit ask (tool
  descriptions); destructive require `confirm=true` + non-empty
  `reason`, enforced in the go service. everything mutating is
  audit-logged, args hashed.
- webhook tokens are secrets: stored service-side at create
  (`DISCORD_ADMIN_WEBHOOK_STORE`, mode 600), redacted recursively from
  every response, never in args/audit/logs; execute only works for
  webhooks this service created, foreign ones error plainly.
- application commands can be registered but this rest-only service
  cannot receive interactions — registered commands will not reply.
  soundboard send needs voice presence rest-only can't provide.
- deliberately absent: guild delete, ownership transfer (api forbids
  bots), gateway/intent features, user-oauth surfaces.

guardrails: mutating tools only on oz's explicit ask in the current
conversation; message sends are one message per call, capped at 2000
chars, text as written — no signature tag: posts from the tacitus
account are tacitus's own voice as an agent, the account name already
says who is speaking (oz, dec 14 2026; supersedes the bouncer-precedent
tag). list limits capped.
ids validated as snowflakes before they reach a url path.

## permissions: administrator, per oz

oz overruled the scoped-permissions design dec 14 2026 ~01:41 cst,
verbatim: "i mean i want it to has administrator privileges tho. lol."
invite integer: **8** (administrator). settled, not relitigated.

the risk, stated once plainly: an administrator bot token is full
control of every server the bot is in — channels, roles, members,
messages, all of it, bypassing channel overwrites. so token hygiene is
the whole game: token only in the box env file (mode 600), never in
chat/git/logs/memory, bot only ever invited to servers oz owns, and
resetting the token in the developer portal is the kill switch if it
ever leaks. the separate-app separation and the tool-level guardrails
(confirm gates, audit log, dry-run apply) stay — those are
ours, not discord's, and they're what stands between a stray tool call
and a wrecked server.

### the scoped alternative oz declined

computed before the overrule, kept as documentation (and as the set
`apply_structure`'s role grants are test-validated against, so a future
downgrade stays a one-line change): integer **1497266253047**.

| bit | permission | why it was in |
|---|---|---|
| 0 | create_instant_invite | invite_create |
| 1 | kick_members | member_kick |
| 2 | ban_members | member_ban/unban |
| 4 | manage_channels | channel create/edit/delete/reorder, overwrites |
| 5 | manage_guild | guild invites list, guild-level reads |
| 7 | view_audit_log | audit_log read |
| 10 | view_channel | see channels at all |
| 11 | send_messages | message_send |
| 13 | manage_messages | pin/unpin, delete others' messages |
| 14 | embed_links | rich announcements |
| 15 | attach_files | images in messages |
| 16 | read_message_history | messages_list |
| 26 | change_nickname | bot's own nickname |
| 27 | manage_nicknames | member_nickname |
| 28 | manage_roles | role CRUD, assign/remove, overwrites |
| 34 | manage_threads | thread archive, see private threads |
| 35 | create_public_threads | thread_create |
| 36 | create_private_threads | thread_create (private) |
| 38 | send_messages_in_threads | message_send in threads |
| 40 | moderate_members | member_timeout |
| 6 | add_reactions | granted to community roles by apply_structure |
| 18 | use_external_emojis | granted to community roles by apply_structure |
| 31 | use_application_commands | granted to community roles (members need it for `/glitch`) |

the last three were in the bot's own set because discord forbids
granting a permission the granter doesn't hold — without them,
`apply_structure` creating the gigglebitch roles would 403. under
administrator that's moot.

hierarchy limits discord enforces regardless: the bot's role must sit
**above** every role it manages or assigns; it cannot grant permissions it
doesn't itself hold; it cannot kick/ban/timeout the server owner or anyone
whose highest role is at/above the bot's. oz dragging the bot role near
the top of the list (below his own admin role) is a setup step, not
optional polish.

## apply_structure

declarative json (roles, categories, channels, overwrites by role name,
`@everyone` special-cased), idempotent by name+type+parent:

- dry-run by default: `discord_structure_diff` / apply without
  `confirm=true` returns the plan (create/update/no-op/orphan) and
  changes nothing.
- apply never deletes: things in the guild but not in the structure are
  reported as orphans, left untouched. deletion stays a named, confirmed,
  per-object tool call.
- overwrites resolve role names to ids after roles exist; unknown role
  names fail the plan before anything mutates.
- first consumer: `config/casuconsulto-server.json` — oz decided dec 14
  ~01:50 cst the server is casuconsulto.click-oriented with gigglebitch
  as one section, so it extends to other properties easily: start here
  (welcome/rules/announcements/projects directory), gigglebitch
  (showcase/bot-commands/presets-and-recipes/support), the lab
  (kinesys/trackist/la-playa/wordspace/toys), making, hangout, back
  room (mod-only); admin/mod/artist/member/bot roles, @everyone can
  chat by default. public-facing server: recovery/personal material
  stays out, same boundary as everywhere else.

## deployment shape (prep only this turn)

ec2 box alongside casu-mcp, systemd unit, loopback :8023, env file mode
600, no public dns, no caddy block — the service is unreachable from
outside the box by design. preview/dev default; prod flip is oz's.
deploy goes through the deployment driver like everything else; flag:
casu-mcp itself still has no deploy-budget registry entry, and this
service will need one too — bootstrap is a registry decision, not invented
here. token installation at deploy time from the mode-600 env in
`.secrets/` (below), never through chat.

## token handover (encrypted paste)

the muse secure vault can't deliver a token into the box env (and can't
format discord's `Bot <token>` header), so handover is an encrypt-only
static page (`tools/token-handover/token-paste.html`, zero external
resources): oz pastes the token in his browser, webcrypto rsa-oaep-2048/
sha-256 encrypts it to a keypair whose private half lives mode 600 in
`.secrets/` (gitignored, never committed), and only the
`casu-discord-token:v1:…` ciphertext crosses chat. fingerprint (sha256 of
spki) is the trust anchor oz compares before pasting:
`6eae 098c 6557 c699 5e74 eaa1 4b14 e2d5 6f7a a5ce 8af2 5f62 ae51 a634
1dd8 a668`. `cmd/token-decrypt` decrypts from stdin/file (never argv,
never prints the token), validates via `GET /users/@me` reporting
username/id only, and upserts the env file mode 600. done dec 14: oz
pasted ciphertext, validated tacitus/1581938477883199589/bot=true.

## setup gotcha (oz hit it live, dec 14 2026 ~01:47 cst)

turning public bot off makes the application private, and saving the
bot page then fails: "Private application cannot have a default
authorization link. Please check that the default authorization link
is set to None in the installation tab." fix, and the order SETUP.md
now uses: installation tab first (guild install, install link = none,
save), then bot page (public bot off). the invite still works via the
manually built oauth2 authorize url (`client_id` + `scope=bot` +
`permissions=8`) — the owner can install a private bot; the default
install link is only the portal-generated one.

## open oz calls

- bot display name/avatar for the new application (suggestion in SETUP.md:
  something plainly admin-shaped, distinct from `mu`).
- whether the casuconsulto structure's role/channel names are right —
  dry-run diff first, oz approves before apply.
- server-wide 2fa: several of these permissions require the *owner*
  account to have 2fa if the guild enables server-wide 2fa. oz's call.
- deploy timing/shape: preview/dev first, prod flip oz's; registry
  entry for this service + casu-mcp still owed.
