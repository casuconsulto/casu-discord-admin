# setup — discord admin bot

two halves: the irreducible oz steps (only you can click these), then
everything tacitus does. token never goes in chat, git, or a screenshot.

## oz steps (~5 minutes)

1. **create the server** (if you haven't): discord → `+` in the server
   rail → create my own → name it casuconsulto.click (gigglebitch is a section). you own it;
   ownership matters, the bot can't outrank the owner and shouldn't.
2. **create the application**: https://discord.com/developers/applications
   → new application → name it something plainly admin-shaped and
   distinct from `mu` (suggestion: `tacitus-admin` — your call, rename
   anytime). this is a *separate* app from the gigglebitch bot on
   purpose: public bot and admin bot never share a token.
3. **installation tab first** (order matters — oz hit this live dec 14
   2026): left sidebar → installation → install link → **none** → save.
   guild install is the context that matters; user install is irrelevant
   here. why first: turning public bot off (next step) makes the app
   private, and saving then fails with "Private application cannot have
   a default authorization link. Please check that the default
   authorization link is set to None in the installation tab." clearing
   the install link first means the bot page saves clean. the invite in
   step 6 still works — it's a manually built oauth2 authorize url, and
   the owner can install a private bot; the default install link is
   just the portal-generated one, which we don't need.
4. **bot user**: left sidebar → bot → add bot → confirm. then:
   - **privileged gateway intents: leave all three OFF** (presence,
     server members, message content). this service is rest-only, no
     gateway connection at all, so it needs none of them. if a future
     feature wants one, that's a new decision.
   - public bot toggle: **off** (only you can add it to servers).
   - requires oauth2 code grant: off.
   - save. (if save throws the private-application error above, step 3
     didn't stick — installation → install link → none → save, retry.)
5. **token**: bot page → reset token → copy. **do not paste it in
   chat.** tacitus sends `tools/token-handover/token-paste.html`; check
   the fingerprint on the page matches the one in chat, paste the token
   there, paste the resulting `casu-discord-token:v1:…` ciphertext in
   chat. it decrypts straight into the mode-600 env. if the token ever
   leaks anywhere, reset it on this page — that's the kill switch, old
   token dies instantly.
6. **invite**: replace `CLIENT_ID` with the application id (general
   information page) and open:
   `https://discord.com/oauth2/authorize?client_id=CLIENT_ID&scope=bot&permissions=8`
   permissions=8 is administrator, your explicit call dec 14 2026.
   scope is `bot` only — no slash commands on this app, `/glitch`
   stays on `mu`. pick the casuconsulto.click server, authorize (and any other server of yours you want it in).
   plainly: an admin bot token is full control of the server. that's
   why it only joins servers you own and the token lives in exactly
   one mode-600 file.
7. **role position**: server settings → roles → drag the bot's role up
   near the top, below your own admin role, above `mod`. administrator
   bypasses channel overwrites but not hierarchy: the bot still can't
   manage roles above its own or act on you.
8. tell tacitus: server created, bot invited, application id (that's
   public, fine in chat), and hand over the token via the encrypted-paste page.

optional, your call: server settings → safety → require 2fa for
moderation. several admin permissions only work on a 2fa-required
server if the *owner* account has 2fa on.

## tacitus steps (after oz's half)

1. install the service on the ec2 box next to casu-mcp: binary +
   systemd unit (`casu-discord-admin.service`), env file mode 600 with
   the token + a generated hmac secret, loopback :8023, no dns, no
   caddy — unreachable from outside the box by design. deploy through
   the driver, preview/dev first; prod flip is oz's.
2. casu-mcp gets the matching hmac secret in its env (preserve-list in
   deploy.sh), `/discord` endpoint verified: unauthenticated 401,
   list-tools, `discord_health`, `discord_whoami`, `discord_guilds_list`
   showing the casuconsulto.click server.
3. `discord_structure_diff` against `config/casuconsulto-server.json` —
   oz reads the plan (creates/updates/orphans), renames anything he
   wants renamed (free before first apply).
4. oz approves → `discord_apply_structure` confirm=true. verify in the
   client: categories, channels, overwrites (welcome read-only, back
   room invisible to @everyone), roles. post the first message in
   #welcome only if oz asks.
5. invite `mu` (the /glitch bot) separately with its own non-admin
   permissions, and give it the `bot` role.

## deployed state (dec 14, 2026)

live on ec2 as casu-discord-admin.service, loopback 127.0.0.1:8023
(8010 was discourse), env mode 600 assembled on the box, casu-mcp
redeployed with matching hmac + DISCORD_ADMIN_BASE. smoke verified:
unauthenticated 401 public, 141 tools, whoami tacitus, both guilds.
server renamed/iconed casuconsulto.click, bot banner/avatar set.
structure dry-run diff shown to oz; apply only on his approval.
deploy-budget registry entries for this service + casu-mcp still owed.

## control surface (phase 1, dec 14 2026)

keyword config via `/tacitus` slash subcommands + `/config` private
thread. see CONTROL-SPEC.md. oz portal steps, only oz can do these:

1. developer portal → tacitus application (`1581938477883199589`) →
   general information → copy the **public key** (public, chat-safe)
   and hand it to tacitus. it lands in the box env as
   `DISCORD_PUBLIC_KEY`; until then `/interactions` 503s fail-closed.
2. after tacitus deploys + caddy route is live: general information →
   **interactions endpoint url** =
   `https://api.casuconsulto.click/discord/interactions` → save.
   discord sends a signed ping; save succeeds only if verification
   works. that save is the live proof.
3. no intents to flip. guild commands register automatically on
   service start (casuconsulto.click only).
