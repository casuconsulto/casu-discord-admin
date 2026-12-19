# tacitus discord bot — control/configuration surface spec v0

oz, dec 14 2026 ~11:24–11:26 cst:

> "i think for your bot it should expose a control/configuration surface
> via slash commands and also be able to invoke a conversational
> configuration surface in a private thread with users who are at the
> same or higher role than it"
>
> "by conversational i mean that it should be keyword based. not an
> llm. just to be clear. but it can be a private thread where all the
> work can be done, or slash commands wherever else"
>
> "we can also include a bidipoqo thing for accessing you but it by
> its very nature will be slow. and then later on i want to include an
> llm aspect to the configuration dialogue etc. having a reactive
> admin bot would be kinda cool"

status: phase 1 live dec 14 2026 (oz exercised `/tacitus status`);
phase 2 live dec 14 2026 (ask lane, see phase 2 outcome below);
phase 3 live dec 14 2026 (dialogue layer, see phase 3 outcome below);
gateway listener live dec 19 2026 (see gateway section). spec-means-build: on oz's go this
builds phase by phase below, no second ask per phase boundary except
where an open call is named.

## what exists today (grounding)

- **casu-discord-admin** (`ozmos343/casu-discord-admin`, go stdlib,
  ec2 loopback 127.0.0.1:8023): holds the tacitus bot token (env,
  mode 600), 141 rest tools behind hmac-signed calls from casu-mcp,
  hash-chained audit jsonl, destructive tools require confirm+reason
  in-service. rest-only: no gateway, no intents, cannot receive
  interactions today. guilds: casuconsulto.click
  `1581939894119301251` (administrator, managed tacitus role
  position 2) and oz's other server `418977829053661196` (hands-off).
- **casu-gitlog** (go, ec2 loopback 127.0.0.1:8024, caddy
  `api.casuconsulto.click/gitlog/*`): github push receiver + two
  120s pollers (blog feed, join hailer) posting as tacitus with
  mode-600 state files. proves the poll-and-post shape.
- **casu-mcp discord module**: the agent-facing mirror of the 141
  tools. stays the full surface; this spec does not shrink it.
- **bidipoqo**: wake system; vm-side local publisher signs freeform
  jobs into `~/hooks/spool/in/`, results in `~/hooks/spool/out/`,
  chains with needs/continuation, origin labels signed into the
  manifest. web api submit is passcode-gated (passcode is not an
  api key; never stored in files/env/logs — connector rule).

## design in one paragraph

one deterministic keyword command core — a table mapping verb →
argument parser → admin operation → reply formatter — with two
front doors: slash subcommands (http interactions endpoint,
ephemeral replies, usable anywhere) and a private thread where the
same verbs are typed as plain text and answered diff-style. no llm
anywhere in phase 1; unknown input gets nearest matches + help,
never a guess. every command is role-gated per invocation and
audit-logged. later phases bolt onto the same core: a bidipoqo
escalation verb that reaches tacitus-the-agent (slow by nature),
then an llm dialogue layer that may only *propose* keyword commands
for human confirmation.

## where it lives (decision)

**extend casu-discord-admin**, not casu-gitlog, not a new service.

- the command core executes admin operations; casu-discord-admin
  already owns the token, the tool implementations, confirm+reason
  enforcement, and the audit chain. a second service would duplicate
  token custody or re-implement hmac plumbing to call the first.
- casu-gitlog is a feed service; config control is not a feed.
  its pollers stay there. (hail/feed on/off verbs below therefore
  need a small control channel admin→gitlog: a shared state file is
  not possible across services cleanly, so gitlog gains a loopback
  `POST /control/{hail,blog,gitlog}` hmac-signed with a new shared
  secret, or the flags move to a config endpoint gitlog polls.
  build picks the smaller; either way loopback-only.)
- new surface in casu-discord-admin:
  - `POST /interactions` — discord http interactions (public via
    caddy, signature-verified; see security).
  - thread poller goroutine — 120s rest polling of registered
    config threads, same shape as gitlog's pollers.
  - command core package (`control.go` + tests) shared by both.
- caddy route: `api.casuconsulto.click/discord/interactions` →
  127.0.0.1:8023/interactions, POST only. everything else on the
  service stays loopback-only; caddy must not expose /v1/tools.
- slash commands registered guild-scoped to casuconsulto.click
  only (instant propagation, no global surface): one root command
  `/tacitus` with subcommands mirroring the verb table, plus
  `/config` as the thread opener alias. registration via existing
  application-command tools; command definitions generated from the
  verb table so slash and keyword grammar cannot drift.

## role gate

oz's words: "users who are at the same or higher role than it."

- literal reading: invoker's highest role position >= tacitus's
  highest role position (currently 2, administrator), or guild
  owner. today that is oz and effectively nobody else.
- alternative reading: admin/mod roles (the config's human roles).
- **default: literal + owner**, checked per command invocation
  (not just at thread open; roles change), on both surfaces.
  read-only verbs (`status`, `help`) use the same gate in v1 —
  simpler, and config state is not public information.
- open oz call #1: literal vs admin/mod. switching later is a
  config flag (`CONTROL_GATE=literal|roles`), not a redesign.
- denied invocations: ephemeral/thread reply "not for you" +
  audit entry. no silent drops (silence reads as broken).

## verb table v1 (config-shaped subset)

deliberately not all 141 tools. full surface stays casu-mcp.

| verb | args | effect | destructive |
|---|---|---|---|
| `help` | [verb] | verb list / one verb's grammar | no |
| `status` | — | feeds on/off, hail on/off+text, locks summary, uptime, last audit seq | no |
| `lock` | #channel | @everyone deny send/thread-create/send-in-threads (377957124096), reactions untouched | no |
| `unlock` | #channel | clear that @everyone overwrite | confirm |
| `hail` | on\|off | join hailer enable/disable | no |
| `hail text` | "template" | set hail template; must contain `{user}`; length-capped | no |
| `feed` | blog\|gitlog on\|off | feed poller/receiver enable/disable | no |
| `slowmode` | #channel seconds | set rate_limit_per_user (0 = off) | no |
| `topic` | #channel "text" | set channel topic | no |
| `role color` | @role #rrggbb | role color cosmetic | no |
| `role name` | @role "name" | role rename cosmetic; refuses `admin`/`tacitus`/`mu` collisions | confirm |
| `config` | — | open (or reopen) caller's private config thread | no |
| `close` | — | archive caller's config thread (thread surface only) | no |

grammar rules:

- case-insensitive verbs; channel/role args accept discord
  mentions (`<#id>`, `<@&id>`) or bare names resolved against the
  guild (ambiguous name → error listing candidates, never pick).
- quoted strings for text args; unquoted trailing text accepted
  where the verb takes one text arg.
- replies are diff-style, one message:
  `locked #git-log: @everyone send/threads denied (was: open)`.
  no-op state says so: `#git-log already locked, nothing changed`.
- destructive verbs (`unlock`, `role name`, and anything added
  later with the flag) echo the exact pending action and require
  the keyword `confirm` as the next message/command within 120s,
  same user, same surface. anything else cancels. reason string
  recorded in audit: `discord control: <user> via <surface>`.
- unknown verb/args: nearest-match suggestions (edit distance)
  + `help` pointer. never execute a guess.
- every execution, denial, and cancellation audit-logged into the
  existing hash chain with surface, user id, verb, args (text args
  truncated), result.

## surface 1: slash commands

- `/tacitus <verb> [options]` subcommands generated from the verb
  table; `/config` opens the private thread.
- replies ephemeral (flag 64) except `config`, whose reply names
  the created thread. destructive slash verbs use a confirm button
  component (interaction) instead of the keyword — same 120s
  window, same user check.
- ack within discord's 3s window: role check + parse are local;
  execution may defer (type 5) then edit the original response.
- guild allowlist enforced before anything else (below).

## surface 2: private config thread

- opened by `/config` or `config` verb; private thread (type 12)
  under #bot-log (back room, invisible to @everyone) named
  `config-<username>`, invoker added, auto-archive 24h. one open
  config thread per user; reopening unarchives the same thread so
  history persists.
- who can be added: only users passing the role gate; bot refuses
  `add` of anyone else (there is no add verb in v1; manual adds by
  oz are his business, but commands from non-gated users in the
  thread are denied + audited).
- thread poller: every 120s, list registered config threads,
  fetch messages after per-thread cursor (mode-600 state file,
  same pattern as gitlog), ignore bot's own messages, parse each
  human message as one command (multi-line = one command per line,
  executed in order, one reply per command). cursor advances only
  after replies post; failures retry next cycle without
  re-executing (command ids = message ids, deduped in state).
- latency ~0–120s per command, stated in the thread's opening
  message so nobody thinks it's broken: "keyword config. i check
  here every couple minutes. `help` for verbs."
- opening message also states the gate and that everything is
  audit-logged.

## phase 2: bidipoqo escalation (`ask`)

verb: `ask tacitus <text>` in thread, `/tacitus ask text:...`
slash. reaches tacitus-the-agent, slow by nature (minutes, not
seconds), labeled as such.

- submission path is the design problem: the local publisher lives
  on the vm (signing key + spool), the bot service lives on ec2,
  and the web api submit is passcode-gated with a hard rule against
  storing the passcode. options, build picks after a spike:
  a. vm-side bridge: small poller on the vm (cron/hook) reading a
     queue the ec2 service writes via an existing authenticated
     channel, submitting through the local publisher with
     `origin=discord-control`, then posting the result back through
     casu-mcp discord tools into the thread.
  b. ec2 service submits via bidipoqo web api with a dedicated
     machine credential if `/submit-machine` supports one that is
     not the passcode (verify; do not assume).
  default assumption: (a). no passcode in any env file, ever.
- job text framing: prefix stating origin (discord config thread,
  user, guild), the ask verbatim, and the boundary: answer posts
  back into a discord thread visible to gated users; no recovery,
  health, or private material in the reply; if the ask needs that,
  reply says so and stops.
- thread flow: immediate ack from the bot ("sent to tacitus,
  job bp-…, this is the slow lane — minutes, maybe longer"),
  result posted when the chain completes, clearly headed
  `tacitus (agent, via bidipoqo):` vs keyword replies which are
  unadorned bot voice. chain needs/continuation handled by the
  existing bidipoqo machinery; a needs-block that requires oz
  surfaces in-thread as a question, not silent stall.
- rate limit: one open ask per user, max text length 2000 chars
  (web cap parity), turn cap tightened for this origin.
- audit: job id + user + timestamps; ask text truncated in audit.

**phase 2 outcome (built + live dec 14 2026):** spike chose (b).
`/submit-machine` accepts a dedicated machine bearer token
(`BIDIPOQO_SUBMIT_TOKEN`, deliberately separate from the ui
passcode; verified in service code and live: no-auth/bad-token 401,
machine token 200 on `/status`), and `/status` polls with the same
token. both services run on the same ec2 box, so no vm bridge was
built: casu-discord-admin submits over loopback (deploy.sh copies
the token from the bidipoqo env on the box, mode 600, never
printed), origin `discord-control`, chain tightened to 3
turns/1800s (retry at service defaults if a per-origin ceiling
rejects the tightened request). ack names the job id ("sent to
tacitus, job bp-…, slow lane"); a 30s poller in the service watches
chain state (open asks persisted in control state, mode 600,
posted-chunk progress persisted so replies resume without
duplicating) and posts the reply headed
`tacitus (agent, via bidipoqo):` — into the thread when asked
there, into the asker's own config thread when asked via slash
(ephemeral ack names it; never the invoking public channel, so the
framing boundary's gated-only visibility holds). needs-blocks
surface in-thread as a question once, polling continues; failures
and a 2h give-up post labeled, never silent. audit:
`control:ask-submit` / `ask-needs` / `ask-reply`, text truncated
(audit stores args hashed). proof dec 14: slash readback shows
`ask` subcommand registered guild-scoped; live round-trip job
`bp-20261214-193049-47636b` — framed test ask submitted through the
same endpoint/token/framing, worker answered "the phase 2 ask lane
works.", the service poller posted the labeled reply into #bot-log
(clearly labeled proof test; the ask record was seeded into state
because only a gated human can trigger the verb), `open_asks`
returned to 0, audit `control:ask-reply` read back. owed: oz's own
`ask tacitus …` / `/tacitus ask` as the human-trigger proof.

## phase 3: llm dialogue layer (sketch only)

later, oz's call to start. shape fixed now so phases 1–2 don't
paint it into a corner:

- llm sits in front of the keyword core, never beside it: freeform
  text in the config thread → llm proposes one or more keyword
  commands (exact grammar) → bot echoes the proposal → human
  `confirm` executes through the same core, gate, and audit.
  no freeform execution path exists to abuse.
- keyword input keeps working verbatim (parser first; llm only on
  parse failure or explicit `chat` mode toggle).
- model choice open (open oz call #2): harness providers exist;
  a small/fast model suffices for grammar translation. cost and
  latency stated in-thread when enabled.
- **grounding (oz, dec 14 ~11:27 cst):** "it would be neat if the
  llm dialogue could be trained on the onboarding context. it
  doesn't need access to all the context, just the parts that make
  it speak and act like you, with a notion that if it needs access
  to anything oz-related i need to be the one okaying it, by
  providing a token via a secret channel etc. so basically how it
  already is meant to work." so: the llm is grounded on the
  agent-onboarding context subset that carries voice and conduct —
  public + operator packs from agent.casuconsulto.click
  (WELCOME.md, packs, knowledge entries), refreshed from that
  source rather than forked into a local copy that rots.
  explicitly NOT full context: no oz-private tier, no memory
  files, no recovery/health material, nothing beyond what the
  onboarding tiers already publish to an arriving agent.
- **oz-related access is token-gated, reusing the onboarding
  design as-is:** if the dialogue needs anything oz-related beyond
  the public/operator subset, oz okays it by providing a token
  through a secret channel — the existing onboarding
  grants/token-issuance design (per-agent named, oz-issued,
  expiring, scoped; credential_ref name-only, never the secret
  value in logs/audit/thread). no token, no access; token
  presentation is the gate, and expiry/revocation behave as they
  already do in that system. reuse, don't reinvent: no parallel
  permission scheme inside the discord bot.
- prompt-injection posture: thread content is data; the llm's
  output is constrained to the verb table by construction
  (proposal must parse), and confirm is human. worst case is a
  bad proposal a human declines.
**phase 3 outcome (built + live dec 14 2026):** surface is both
shapes the sketch allowed: `chat <text>` in the config thread and
`/tacitus chat text:...` slash (generated from the verb table), plus
`chat on|off|status` — with chat mode on, unknown-verb thread input
routes to the dialogue layer; keyword verbs always parse first and
run verbatim either way. the llm returns json
`{reply, commands, needs_oz_token}`; proposals are validated against
the verb table (max 3 commands, chat/token/confirm/decline verbs
refused, token material refused), echoed, and pended in the same
confirm store as destructive verbs — `confirm` keyword or slash
button executes each command back through the core unconfirmed, so
gate/rate/audit apply per command and a destructive verb inside a
proposal still pends for its own confirm. `decline` cancels
explicitly. grounding: voice/conduct subset extracted from
`agent.casuconsulto.click/packs/small.md` (the "how to work with oz"
section), fetched + ttl-cached (1h, stale-on-error, built-in fallback
if never fetched), refreshed from source, no forked copy; an
operator-scoped token session adds `packs/medium.md`. no oz-private
material, memory files, or recovery/health context is fetched or
held. token gate reuses the onboarding contract as-is
(`token_lib.verify_token` ported to go: sha256, constant-time
compare, revoked/expiry/scope): ec2 verifies against hash-only logs
only — the casu-mcp web-minter log on the same box (oz's minting
surface, revocation immediate) plus a synced subset of
token_minted/token_revoked events deploy.sh extracts from the
operator grants log (vm-minted tokens/revocations land at next
deploy). presentation is private-thread only (`token casu_tok_...`,
deliberately no slash subcommand — slash would ride interaction
payloads); the bot deletes the presenting message immediately and
warns loudly if deletion fails, the session is memory-only bound to
user+thread, capped at 4h and the token's expiry, re-verified
against the logs every turn so revocation kills it, and only
token_id + fingerprint are ever echoed/audited (audit input is
redacted before hashing; plaintext is never persisted). safer
presentation considered: a one-time web form would keep the token
out of discord entirely, but adds a public surface to secure; the
delete-immediately thread flow keeps exposure to the poll interval
in a gated private thread, and short ttl + revoke bound the rest —
oz can revisit. model: `openai/gpt-oss-20b` on groq, smallest
adequate chat model in the account's live catalog (llama-3.1-8b no
longer listed, allam-2-7b arabic-focused); key copied on-box from
the kinesys env by deploy.sh (bidipoqo-token pattern, never
printed); swap is env only (`CHAT_API_BASE`/`CHAT_API_KEY`/
`CHAT_MODEL`, any openai-compatible endpoint, preserved across
deploys). **model picker (oz dec 14 ~13:46 cst, default ratified):**
`model` verb lists current/default + chat-capable catalog fetched
live from the configured endpoint's `/models` (1h cache,
stale-on-error, current+default fallback; whisper/tts/guard/
safeguard/embed/orpheus etc filtered by modalities + id heuristics),
`model <name|number>` swaps, `model default` resets to
`openai/gpt-oss-20b`. pick persists in `state/control.json`
(mode 600, deploy never overwrites state); precedence persisted
pick > `CHAT_MODEL` env bootstrap > built-in default. next chat
turn uses the pick; a pick that vanishes from the catalog (or
errors) falls back to default for that turn with an in-thread
note, never a hard failure. unknown names refused with nearest
matches. not destructive (no confirm; gated + audited, reversible,
touches nothing in the guild). `/tacitus model` carries catalog
choices when they fit discord's 25 cap (live dec 14: 4 chat models
of 11 listed — allam-2-7b, gpt-oss-120b, gpt-oss-20b,
qwen/qwen3.8-27b — choices registered + read back), else free
string + validation. picker lists the configured endpoint only;
multi-provider picking out of scope, provider swap stays env.
proof: unit suite (list/filter/set-by-name+number/unknown/
reset/persist-across-core/gate/vanished-fallback/catalog-down/
slash choices), real groq turn on gpt-oss-120b from the box
(0.16s), persisted-pick + restart healthz round-trip, left on
default; oz's own `model` in thread/slash is the human proof. cost/latency stated in-thread on `chat on`/`chat status`
(~a second a turn, fractions of a cent, free-tier eligible; live
proof turn 0.31s / 619 tokens). prompt-injection posture: thread
text is data in the system prompt, and structurally the worst case
is a declinable proposal — injection tests cover self-confirm,
token-verb, off-table, over-cap, and non-json proposals, all
declined by construction with nothing pended. proof dec 14: unit
suite green (proposal/confirm/decline, parser-first, gate refusal,
destructive re-pend, injection, packs fetch/cache/fallback, token
mint-shape/revoke/expiry/scope with plaintext absent from state +
audit); throwaway token `tok-8bb528bd2e05` minted via the driver
(context:operator, 30m, tacitus-issued), verified by the go port
against the real grants log, synced hash-only to ec2, revoked, and
refusal verified — plaintext never printed, absent from repo/logs,
capture shredded. live components: healthz `chat_configured:true`
model `openai/gpt-oss-20b`; slash readback shows `chat` registered
guild-scoped and no `token` subcommand; packs fetched live from
agent.casuconsulto.click; real groq turn from the box with the
service env + fetched voice grounding proposed
`feed blog off` + `slowmode #general 10` from ambiguous freeform
text. owed: oz's own `chat ...` + `confirm` in his config thread
(and a `token ...` presentation if he wants the oz-private lane
exercised) as the human-trigger proof — only a gated human can
trigger the verb, so no seeded execution was faked.


## gateway listener (built dec 19 2026)

oz dec 19 2026: "build the gateway listener because we might have
other things we want it to do in the future that would benefit from
having that" — after the config-thread poll lag (120s, then 10s)
made the rest-only tradeoff visible. message content intent enabled
by oz in the portal the same night (limited flags).

- **extensible event surface** (`gateway.go`): handlers register by
  dispatch event type via `gatewayClient.on(type, handler)`, run in
  arrival order on one dispatch goroutine (bounded queue, drops
  counted + logged). v1 handler: `MESSAGE_CREATE` in a registered
  config thread -> `processThreadMessage`, the same path the
  poller feeds. **adding a handler or an intent is an oz ask**, not
  a drive-by: each new event type is new surface on an
  administrator bot. seams ready for: `GUILD_MEMBER_ADD/REMOVE`
  (instant hail + part messages; hailer still polls in casu-gitlog
  until a handler is asked for), `MESSAGE_REACTION_ADD/REMOVE`.
- **intents**: GUILDS, GUILD_MEMBERS, GUILD_MESSAGES,
  GUILD_MESSAGE_REACTIONS, MESSAGE_CONTENT. presence intent is
  enabled in the portal but deliberately not subscribed (least
  surface).
- **dedupe**: gateway + poller share persisted seen ids and an
  in-flight claim; a message executes exactly once whichever door
  arrives second. reply-post failure releases the claim so the
  poller retries.
- **poller fallback**: 120s while gateway healthy, back to
  `CONTROL_POLL_SECS` (10s ec2) when down/off. `GATEWAY=off` is
  the kill switch (poller-only, pre-dec-19 behavior).
- **connection**: stdlib-only websocket client (repo keeps zero go
  deps), heartbeat with ack-miss zombie detection, resume with
  session+seq, invalid-session re-identify, jittered exponential
  backoff, auth/intent close codes (4004/4010-4014) fatal-stop
  instead of reconnect-looping.
- **allowlist**: events outside casuconsulto.click never execute;
  cult-guild message events refused + audited (throttled 1/min so
  an active channel can't flood the audit chain).
- **any-channel commands** (oz dec 19 2026, "i should be able to
  run commands in any channel"; `channelcmd.go`): keyword verbs run
  in any casuconsulto guild channel for gated users. trigger:
  `@tacitus <verb> ...` explicit, or bare `<verb> ...` only when
  the whole one-line message strictly parses as a valid command
  (per-verb grammar shape) — chatter starting with a verb word
  ("status of the build?") stays silent. non-gated users get
  silence in public (no denial spam; audit throttled 1/min/user),
  config thread keeps explicit denials. `chat`/`ask tacitus`/
  `model`/`token`/`close` stay config-thread only, refused plainly
  in public. destructive confirm is same-channel + same-user +
  120s (pending key includes channel). replies post in-channel,
  mentions never ping. dedupe: in-flight claim by channel+message
  id held 5 min against resume replay; poller still config-thread
  only.
- **visibility**: `status` verb + `/healthz` report gateway
  connected/since/events/last-event/reconnects/fatal.

## explicitly out of scope / phase-gated

- **part/leave messages**: gateway + GUILD_MEMBERS intent now
  exist (dec 19 2026), so this is a handler away — still gated on
  oz asking for that handler (see gateway section).
- full 141-tool exposure via discord: no. casu-mcp remains that
  surface.
- cult server (`418977829053661196`): explicitly out. guild
  allowlist contains casuconsulto.click only; commands elsewhere
  are refused + audited even though the bot is administrator there.
- dm surface: no. thread + slash only.

## security

- **interactions endpoint**: verify ed25519 signature
  (`X-Signature-Ed25519` over timestamp+body) against the
  application public key on every request; reject stale timestamps
  (>5 min) as replay protection; type-1 ping → pong only after
  verification. public key is public — env/config, not a secret.
  unsigned/badly-signed → 401, counted, rate-limited at caddy.
- **guild allowlist** checked before parse: casuconsulto.click
  only v1.
- **role gate** per command (above), owner always passes.
- **rate limits**: per-user command cap (e.g. 20/min slash,
  thread poll naturally bounds thread surface), global cap on
  interactions endpoint, 429s from discord honored as today.
- **confirm+reason** for destructive verbs, same in-service
  enforcement style as existing tools; confirm window 120s,
  single-use, bound to user+surface+exact pending action hash.
- **audit**: existing hash-chained jsonl; control commands are
  entries like tool calls, with surface + user. no new log to
  forget to check.
- **secrets**: bot token stays ec2 env mode 600; interactions add
  no secret (public key only); admin→gitlog control secret mode
  600 both ends; bidipoqo passcode never stored anywhere;
  publisher key never leaves the vm.
- **thread privacy**: private thread under back-room #bot-log;
  thread membership is not the gate — per-command role check is,
  so a manually-added non-gated user still cannot execute.
- **content boundaries**: nothing from oz's recovery/health/
  private material enters discord through any phase; phase 2 job
  framing states it, phase 3 llm gets no such context to leak.
- **failure mode**: if the interactions endpoint or poller dies,
  discord config stops working and nothing else does; casu-mcp
  surface unaffected. healthz reports poller last-cycle + endpoint
  signature-failure count.

## oz portal checklist (only oz can do these)

1. developer portal → tacitus application
   (`1581938477883199589`) → general information: copy the
   **public key**, hand it to tacitus (it's public; chat is fine).
2. after tacitus deploys the endpoint and gives the url: set
   **interactions endpoint url** to
   `https://api.casuconsulto.click/discord/interactions` and save
   (discord sends a signed ping; save succeeds only if verification
   works — that's the proof).
3. ~~nothing else~~ dec 19 2026: privileged intents flipped by oz
   (presence/members/message-content all on in portal; gateway
   subscribes all but presence).

## build order + proof per phase

- **phase 1**: command core + verb table + tests (parse, gate,
  confirm, unknown-verb suggestions, diff replies) → interactions
  endpoint + signature tests (fixture payloads, bad sig, stale
  timestamp) → slash registration readback → thread poller +
  state/dedupe tests → deploy ec2, caddy route, oz portal steps →
  live proof: `/tacitus status` ephemeral, `/config` thread,
  `lock`/`unlock` round-trip on a scratch channel, denied command
  from a non-gated account if available (else unit proof stated),
  audit entries read back.
- **phase 2**: spike submission path (a vs b) → bridge → live
  proof: `ask tacitus` round-trip into the thread with job id,
  ack, labeled reply; rate-limit refusal proof.
- **phase 3**: separate go from oz; proposal/confirm loop proof
  with deliberately ambiguous input; injection attempt in thread
  text produces at most a declinable proposal.

## open oz calls

1. role gate: literal same-or-higher (default) vs admin/mod roles.
2. ~~phase 3 model choice~~ resolved dec 14: gpt-oss-20b default,
   picker verb swaps within the configured endpoint.
3. hail/feed control channel shape (admin→gitlog hmac endpoint vs
   polled config) — tacitus picks smaller unless oz cares.
4. verb additions beyond v1 table (e.g. announce, pin, purge) —
   each new verb is a row + tests; destructive ones get confirm.
