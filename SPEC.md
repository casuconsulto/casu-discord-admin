# discord admin bot + casu-mcp discord module — spec v0

oz, dec 14 2026 ~01:37 cst: "build the admin bot and mcp tools for it. i am
going to create a discord server for gigglebitch."

status: building same turn (spec means build). not deployed. no token exists
yet; nothing here touches a live server until oz creates the application,
supplies the token through secure entry, invites the bot, and approves the
first structure apply.

## why a separate application

gigglebitch already has a public-facing discord bot (`mu`, `/glitch`,
token on the ec2 box). this admin bot is a **separate discord application
with its own token**, on purpose:

- the public bot is invited into other people's servers someday; the admin
  bot only ever joins servers oz owns. a leak of one token is not a leak
  of both, and revoking one doesn't kill the other.
- admin permissions (manage channels/roles, ban, kick) never ride along
  with the fun bot. least privilege per application, not per hope.
- bots cannot join group dms. this surface is guild channels and threads
  only — no dm tools, no group-dm tools, by construction.

## architecture

```
muse ──oauth──> casu-mcp /discord (python module, existing chassis)
                    │  hmac-signed http, loopback only
                    ▼
              casu-discord-admin (go, stdlib only, loopback :8010)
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

reads: `discord_health`, `discord_whoami`, `discord_guilds_list`,
`discord_guild_get`, `discord_channels_list`, `discord_channel_get`,
`discord_roles_list`, `discord_messages_list`, `discord_message_get`,
`discord_threads_list`, `discord_invites_list`, `discord_members_list`,
`discord_member_get`, `discord_audit_log`, `discord_structure_diff`
(dry-run).

writes (oz's explicit ask only, in tool descriptions and server-side):
`discord_channel_create/edit/reorder`, `discord_role_create/edit`,
`discord_role_assign/remove`, `discord_overwrite_set/clear`,
`discord_message_send/edit/pin/unpin`, `discord_thread_create/archive`,
`discord_invite_create`, `discord_member_timeout` (incl. clear),
`discord_member_nickname`, `discord_apply_structure`.

destructive (additionally require `confirm=true` **and** a non-empty
`reason`, enforced in the go service, not just described):
`discord_channel_delete`, `discord_role_delete`, `discord_message_delete`,
`discord_invite_delete`, `discord_member_kick`, `discord_member_ban`,
`discord_member_unban`.

deliberately absent: guild delete, ownership transfer, dm/group-dm,
webhook management, bulk message delete, anything voice. adding one is a
new decision, not a config flag.

guardrails, bouncer precedent: mutating tools only on oz's explicit ask in
the current conversation; message send is one message per call, capped at
2000 chars, and always ends with ` -- tacitus` appended server-side if
missing, never doubled, body truncated never the tag. list limits capped
(messages ≤100, members ≤200, audit ≤100). ids validated as snowflakes
before they reach a url path.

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
(confirm gates, audit log, tacitus tag, dry-run apply) stay — those are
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
- first consumer: `config/gigglebitch-server.json` in the admin repo —
  small glitch-art community structure (welcome/rules, announcements,
  showcase, help, bot-commands for `/glitch`, feedback, off-topic,
  mod-only category; admin/mod/artist/member/bot roles).

## deployment shape (prep only this turn)

ec2 box alongside casu-mcp, systemd unit, loopback :8010, env file mode
600, no public dns, no caddy block — the service is unreachable from
outside the box by design. preview/dev default; prod flip is oz's.
deploy goes through the deployment driver like everything else; flag:
casu-mcp itself still has no deploy-budget registry entry, and this
service will need one too — bootstrap is a registry decision, not invented
here. token installation happens at deploy time from oz's secure entry,
never through chat.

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
- whether the gigglebitch structure's role/channel names are right —
  proposal is ready to diff, renaming before first apply is free.
- server-wide 2fa: several of these permissions require the *owner*
  account to have 2fa if the guild enables server-wide 2fa. oz's call.
- when to deploy: after token + invite, tacitus installs and smoke-tests
  (whoami, guilds, dry-run diff), oz approves the real apply.
