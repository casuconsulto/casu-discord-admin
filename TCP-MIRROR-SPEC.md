# tcpbot mirror — discord split spec v0

oz, dec 14 2026 ~13:47 cst: tacitus mirrors the tcpbot/[0] operator
spirit; mu mirrors the fun/silly side (markov chainsaw, excuse/success
db + a reason to use it, arithmetic encoder, etc).

oz, dec 14 2026 ~13:57 cst (corpus ruling, paraphrased only where
marked): seed from tcpbot, labeled; train over time; a notice in the
server that chats train markov + arithmetic models for mu. public
chat/discord logs anyway; no logger/explorer (out of scope). output is
never intended to be speaking as anyone; it may mock; misuse is on the
person construing it that way.

oz, dec 14 2026 ~13:58 cst:

> "i want mu to have an ai feature wired into it where it can just
> speak as a live participant. but i want it to have some sort of
> cheap method to decide whether or not to speak. and it has to be
> enabled in a room to be a conversational participant."

oz, dec 14 2026 ~13:59 cst (persona amendment): mu's ai participant
"should also be somewhat more absurd than the tacitus voice. maybe
like it's from a different reality where language works slightly
differently."

oz, dec 14 2026 ~14:24 cst (toilet png amendment): toilet/figlet
banners render png too — color filters and fonts preserved, same
render pipeline/cache as ansi art (§8.1, §8.2). folded into phase 2.

oz, dec 14 2026 ~14:25 cst (dual surface amendment): keep the
`:colon` keyword syntax AND slash named params with tab completion.
one command table for mu + tacitus, shared parser, help generated
for both surfaces, slash types/choices/autocomplete (art, model,
channel, role). mu implements in phase 2; tacitus in phase 5 (§8, §9).

status: phase 1 is this spec. phase 2 (mu clown core, dual
surface, seed labeled, notice live, art/toilet png) and phase 3
(passive trigger table, karma voting, s/// + tr/// recent cache,
url recording, live training + opt-out gate) are built, deployed
to ec2, and selftest-proven in #bot-commands (dec 14 2026).
phase 5 (tacitus operator mirror + event seam, §7/§9) is built,
deployed to ec2, and proof-labeled in §12 (dec 14 2026). phase 4
(mu ai participant, §10) is built, deployed to ec2, and
selftest-proven in #bot-commands only (dec 14 2026): room awake
there at absurdity 2 with announcement + topic marker, gate log
speak/skip read back, real groq generation in persona. defaults
shipped: generation `openai/gpt-oss-20b` (picker `/mu ai model`),
classifier pinned `llama-3.1-8b-instant`, unprompted budget
12/hr/room + 60/hr server + 90s cooldown, daily token cap
200,000. classifier rate <5% is a target until a week of gate
logs exists. spec-means-build: on oz's go, phases 2–5 build
in order, no second ask
per phase boundary except the open calls in §14. preview/dev
first, prod flip is oz's, deploys through the driver with the deploy
token observed live before anything is called live. every phase
commits granularly in its repo(s) and pushes; this spec stays
byte-identical in casu-discord-admin, gigglebitch-bot, and the specs
history repo (`specs/tcpbot-mirror-discord.md`).

lowercase everywhere, proper nouns excepted. no `-- tacitus` tag on
discord (oz, dec 14): the tacitus account speaks in its own voice, mu
in its. neither bot ever signs the other's output.

## 1. what exists today (grounding, read dec 14 2026)

- **tacitus** — `ozmos343/casu-discord-admin`, go stdlib, ec2 loopback
  `127.0.0.1:8023`. rest-only: no gateway, no intents, no presence.
  administrator (permissions=8, oz's explicit call) in
  casuconsulto.click `1581939894119301251`; also present in oz's other
  server `418977829053661196`, hands-off. surfaces: 141 hmac-signed
  rest tools for casu-mcp, `/tacitus` slash subcommands + `/config`
  private thread (keyword core, role-gated same-or-higher + owner,
  destructive verbs confirm-gated, hash-chained audit), ask lane
  (bidipoqo), chat dialogue layer (llm proposes, human confirms),
  model picker. it cannot hear ordinary channel messages and this
  spec does not give it a gateway: anything that must *listen* is
  mu's job or a poller's.
- **mu** — `ozmos343/gigglebitch-bot`, python/discord.py, ec2, thin
  client for the gigglebitch api. gateway client already:
  `discord.Intents.default()` + `intents.message_content = True`
  (bot.py, with the comment that the intent is enabled in the
  portal — builder threads are driven by plain messages). existing
  `on_message` only handles builder threads and ignores bots.
  `/glitch`, `/library`, `/preset`, `/palette`, `/dsl` are global;
  `/ransom` is guild-gated fail-closed (`RANSOM_GUILD_ONLY=1` +
  `RANSOM_GUILD_ID`, 10s per-user cooldown) — the pattern every mu
  clown verb copies. mu is the public-facing bot that may someday
  join other people's servers; the clown surface must never leak
  there by default.
- **casu-gitlog** — go, ec2 loopback `127.0.0.1:8024`: github push
  receiver, blog feed poller, join hailer, posting as tacitus.
  relevant here as an *emitter* (push/feed events) and as proof of
  the poll-and-post shape, not as a home for clown state.
- **tcpbot/[0]** — ruby/cinch on the cloudzy box,
  `/srv/projects/tcpbot`, plugins in `plugins/`, sqlite at
  `etc/extendobot.sqlite3` (mode 600, oz-owned). semantics below are
  cited from those sources as read dec 14 2026; where discord forces
  a divergence it is named as a divergence, not smuggled.

## 2. the split

one bot is the operator, one bot is the clown. the test for any verb:
*does it change state someone is accountable for, or does it make the
room sillier?* accountable → tacitus, gated and audited. silly → mu,
guild-gated and cooldown'd. a few verbs exist on both sides with
different powers (help, url, excuse/success) — the shared store in
§7 is what keeps them one system instead of two toys.

| tcpbot plugin | tacitus (operator) | mu (clown) | notes |
|---|---|---|---|
| Markovian (`:markov`, `:chainsaw`) | — | ✅ generate, chainsaw, live training | §5, §6 |
| ArithLex (`:arith*`) | — | ✅ encode/decode/stats, live training | exact rational, §6.3 |
| Circumstantial (`:excuse`, `:success`, `.add`, `:github`) | ✅ emits on real failures/wins; manual verbs in config surface | ✅ manual verbs, `good bot`/`bad bot`, `.add` | shared db, §7 |
| Barf (`:barf`) | — | ✅ | |
| Unixfun (`:fortune :cowsay :figlet :toilet*`) | — | ✅ | pure-python render, no shell; toilet banners png by default (oz 14:24) |
| SocialEyes (triggers) | — | ✅ | exact trigger table, §8.3 |
| Voteage (`user++`, `:score`) | — | ✅ karma | |
| Regices (`s///`, `tr///`, `m//`) | — | ✅ `s///` + `tr///` on recent visible messages only | `m//` log search **not ported** — logger/explorer out of scope (oz) |
| Say (`:say`, `:say #chan`) | ✅ admin-gated, audited, channel allowlist | — | mu never ventriloquizes |
| Reminder (`:remind*`) | ✅ self reminders, dm delivery | — | personal state = operator side |
| URLThief (`:url*` + listener) | ✅ query: rand/find/list | ✅ records from public channels; rand for fun | shared store, §7.3 |
| URLInfo (auto title) | ✅ on-demand title lookup | — | no auto-title spam; ssrf-guarded fetch |
| Throttle (`:throttle*`) | ✅ configures targets (acl≥50 → admin/mod) | enforces its own targets | config in shared store |
| Help (`:help`, fuzzy suggest) | ✅ extends existing `help` verb | ✅ `/mu help`, unknown-`:verb` suggestion | each lists its own surface |
| PlugTool (`:plug*`, `:commands`) | ✅ `plug` verb: both bots' modules + state | ✅ `/mu plug` (own modules) | tacitus is the registry of record |
| Artism (`:art*`, 56,443 pieces) | hide/unhide only | ✅ play/search/capture | §8.2, biggest clown asset |
| NowPlaying (`:np`, `:np.link`) | ✅ | alias `:np` read-only | uncommitted on box, not in inventory clone; anyone, silent when idle (§5) |
| ai participant (new, oz dec 14) | — (tacitus has ask/chat lanes already) | ✅ per-room opt-in, cheap gate, absurd persona | §10, phase 4 |

explicitly **not** ported, ever, under this spec: Loggr / any message
logger or log explorer (oz: out of scope), `m//` history search,
RawCmd/RawDog/DynPlug-style arbitrary execution or hot plugin loading
from chat, ACL self-service. if oz wants those, they get their own
spec and their own threat model.

## 3. ground rules (both bots)

1. **guild gate, fail-closed.** every mu clown/ai/training behavior
   runs only in casuconsulto.click `1581939894119301251`
   (`MU_CLOWN_GUILD_ID` env, default unset = clown surface off,
   exactly the `/ransom` pattern). tacitus mirror verbs ride the
   existing interactions guild allowlist. oz's other server
   `418977829053661196` is untouched: no clown verbs, no training, no
   ai participant, no url recording, tacitus stays hands-off there.
   `/glitch` and friends keep working wherever mu already is.
2. **public channels only** for anything that listens (training, url
   recording, triggers, ai participant, `s///` cache): a channel
   counts as public iff `@everyone` can view it and it is not in the
   back room category. mod-chat, bot-log, any private thread, any
   dm, and any channel whose overwrites deny `@everyone` view are
   never eligible, even if an admin asks — eligibility is computed
   from permissions, not from a hand-kept list that can rot. feed
   channels where `@everyone` cannot send (`#git-log`, `#blog`,
   `#git-misc`, `#welcome`, `#rules`, `#announcements`, `#projects`)
   are not trained on either: nobody chats there, and bot/feed text
   is not corpus.
3. **bots never train, never trigger.** messages from any bot account
   (including mu and tacitus) are excluded from training, url
   recording, karma, triggers, and the ai gate. command invocations
   (slash, `:verb`, `mu …`) are excluded from training. deleted
   messages: mu only ever sees what the gateway delivered; a delete
   event for a message still in the recent-message cache removes it
   from that cache, and nothing raw is persisted to delete later
   (§6.4) — aggregates cannot be unmixed, which the notice says.
4. **lowercase, no tag, no impersonation.** output is mu's or
   tacitus's own voice. markov/arith output is labeled by the verb
   that produced it, never presented as a member speaking, never
   attributed to a member. it may mock (oz); it may not put words in
   a named person's mouth. `{someone}` expansions pick a present
   member's name the way tcpbot did — that is teasing, not quoting,
   and stays.
5. **cooldowns are part of the verb**, not an afterthought (§8, §9
   tables). every passive behavior has a per-channel floor; every
   active verb a per-user floor. throttle config (§9.5) can tighten,
   never loosen below the spec floor without an oz call.
   **admin exemption (oz, dec 14 2026, live: "I AM ADMIN. I GET 0
   COOLDOWN"):** server owner + admin role are exempt from **all**
   mu cooldowns/rate limits — clown verbs (user + channel),
   triggers, karma pair, regice, did-you-mean, flavor-add daily
   cap, `/ransom` (`/glitch` has none), and every tacitus verb
   (per-verb cooldowns, 20/min rate limit, throttle config, event
   phrase caps when the actor is owner/admin). exempt use is neither
   checked nor recorded, so it never starts a channel cooldown
   that blocks anyone else. participant budget/cooldowns (§10.3)
   gate unprompted speech only and never block exempt commands.
6. **audit where accountable, log where silly.** tacitus verbs ride
   the existing hash-chained audit. mu logs gate/cooldown/verb
   decisions to its journal + the clown store's event log (reason
   strings, no raw message text beyond what §6 allows).
7. **fail closed on cost and on ambiguity.** no model key, no budget,
   store unreachable, intent missing → the feature is off and says
   so in `status`, never silently degraded into spending or
   guessing.

## 4. mu gateway + intents (what oz may need to click)

mu already has the gateway and the message-content intent:
`bot.py` sets `intents.message_content = True`, portal-enabled, for
the preset-builder threads. **no portal toggle is needed for this
spec** — the clown triggers/training/ai gate ride the intent mu
already holds. the privacy line is therefore already true today
(mu can read messages); what phase 2 adds is announcing it in the
server (§6.6), not acquiring the capability. Server Members and
Presence intents are **not** requested: karma/score resolve members
from message context and rest lookups, `{someone}` from recent
speakers, join events stay with casu-gitlog's poller. fewer
privileged intents = smaller blast radius if mu ever joins foreign
servers.

- **graceful degrade (defensive, not expected):** if the gateway
  ever refuses the intent (`PrivilegedIntentsRequired` — e.g. the
  portal toggle gets flipped off), mu restarts its client without
  `message_content`: slash commands (`/glitch`, `/ransom`, `/mu …`)
  keep working, keyword verbs/triggers/training/ai participant are
  off, `/mu status` and the journal say `message_content: missing —
  listening surface off`, and tacitus `status` surfaces the same via
  the shared store heartbeat (§7.1). no crash loop, no silent
  half-listening. the oz step in that world is one toggle: developer
  portal → gigglebitch application → Bot → Privileged Gateway
  Intents → Message Content Intent on.
- tacitus gains **no** gateway and **no** intents under this spec.
  its keyword surface remains the `/config` private thread (polled)
  plus slash. that asymmetry is the design: the admin token never
  sits on a listening socket.

## 5. faithful semantics — what tcpbot actually does

cited from `/srv/projects/tcpbot/plugins/*.rb` + `classes/Markov.rb` +
`classes/Util.rb`, read dec 14 2026. port = faithful recreation
(standing rule); divergences are listed per plugin and are only
where discord or safety forces them.

- **Markovian.rb / Markov.rb.** order-1 word chain (`Markovin8or.new(2)`
  = head word + one tail word). listens to channel messages, skips
  `:`-commands, a hardcoded bot-nick list, and all-number messages.
  cleanup before training: urls stripped (http/https/ftp/gemini/
  gopher/irc/ssh), non-printables stripped, punctuation runs of 3+
  collapsed to one, `##,##` number-crap and 8+-digit sequences
  stripped, whitespace squeezed. storage: `markov_ngrams(head, tails)`
  where tails is a json list with duplicates — frequency *is* the
  weight. `:markov [length] [seed]`: default length 4–33 words
  (`4+rand(30)`), capped 256; seed may be multi-word (last word is
  the chain head, the rest is echoed prefix); unknown seed → excuse
  + "(nurga wtf i just couldn't find anything for …)"; empty db →
  "markov database is empty! talk to me first or chainsaw a URL."
  `:chainsaw <url>` / `:markov.chainsaw <url>`: fetches the page,
  strips html tags line by line, trains every line, announces
  "chainsaw engaged", ends with a success phrase +
  "(CHAINSAW SUCCESSFUL!)"; bad url → excuse + "(that URL you
  provided was SUS AF bruh)".
- **ArithLex.rb.** arithmetic coding over a character model. tokens =
  lowercased `[a-z0-9 ]` chars, spaces squeezed. learns bigram
  transitions `prev → next` (with `<START>`/`<END>`) per scope
  `server:channel` **and** `server:global`, from every non-command
  channel message (skips `: ! ;` prefixes and ansi-art lines).
  decode: number in [0,1) — decimal, fraction `3/7`, or bare integer
  `42` meaning `0.42` — walks nested intervals, max 64 symbols,
  repetition-loop guard. encode: text (≤64 chars) → interval →
  decimal string. smoothing `alpha = 1/20` toward unigrams, floor
  weight `1/10_000_000`. `:arith.stats`, `:arith.clear` (acl 50),
  `:arith.backtrain` (acl 50, trains from historical logs),
  `:arith.global.*` variants. channel model empty → falls back to
  global, labeled `[global]`. exact-rational details in §6.3.
- **Circumstantial.rb + Util.rb.** `excuses(string unique)`,
  `success(string unique)`; seeded defaults if empty (10 excuses,
  7 successes). `:excuse` / `:success` reply `nick: <phrase>`;
  `:excuse.add` / `:add-excuse`, `:success.add` / `:add-success`
  insert-or-ignore and answer with a success phrase on insert, an
  excuse on failure. phrases expand `{nick}/{user}`, `{someone}/
  {randuser}` (random channel member), `{channel}/{chan}`, `{bot}`,
  `{server}`, `{time}`, `{date}`, `{day}` (lowercase), `{rand}`
  1–100, `{pct}`, `{hex}`, `{err}` (random errno name), `{cmd}`.
  unknown vars pass through untouched. `:github` / `:bot.github`
  replies the tcpbot repo url. crucially, `getExcuse()`/`getSuccess()`
  are called *all over* tcpbot as the failure/success voice
  (chainsaw, markov seed miss, url find miss, fortune failure,
  reminder storage, plug literal-command joke) — that ambient use,
  not the manual verb, is the spirit §7.2 ports.
- **Barf.rb.** `:barf [user]` → action reply "barfs on <user>",
  default target self.
- **Unixfun.rb.** `:fortune` (short fortune, ≤6 lines), `:cowsay
  <text>` (bubble width 45, pure-ruby fallback), `:figlet <text>`
  (= toilet), `:toilet [-f font|-r] [-F filter]... <text>`,
  `:toilet.fonts [filter]` (15 random or search, paste if more),
  `:toilet.filters`, `:toilet.random`, `:toilet.throttle`.
  `unix.`-prefixed hierarchical forms + bare legacy aliases.
  multi-line output goes through the throttle (group/line/group
  delays).
- **SocialEyes.rb.** passive regex triggers, 5s cooldown per pattern:
  `^h$`→"h", `^same$`→"[✔] Same", `^hi$`→"yes helo", `^the$`→"the",
  all-5s→five_alive (random `etc/5ive/*.5ive` banner or "5"),
  `good bot`→success phrase, `bad bot`→excuse, `queed squad`→
  "QUEED SQUAD RE%", `re%`→"RE% 5 EVR". first match wins.
- **Voteage.rb.** listener: `(.+)(\+\+|--)` where the prefix exactly
  names a present channel user → vote row (user, server, voter,
  ±1). `:score <user>` → sum. no self-vote check, no cooldown in
  the original (divergence in §8.3).
- **Regices.rb.** `s/<search>/<replace>/[gimx]` and `tr/<from>/<to>/
  [sc]` operate on the most recent matching *logged* message,
  replying "What <user> *meant* to say was: <nick> <rewritten>".
  `m//`/`q//` search logs. discord port: recent-visible cache only,
  no log (§3, §8.3).
- **Say.rb.** `:say <text>` echoes; `:say #chan <text>` speaks into
  another channel. acl-hooked.
- **Reminder.rb.** `:remind <text>` stores (user, server, timestamp,
  content), answers success/excuse; `:remind` / `:remind.list`
  lists own; `:remind.rm /<regex>/[g]` deletes first/all matching
  own reminders. no due-time scheduling in the original — it is a
  pocket notebook, not an alarm (divergence option in §9.3).
- **URLThief.rb.** listener stores every url (http/https/ftp/gemini/
  gopher/irc/ssh) with channel/time/server; `:url` / `:url.rand`
  random recall; `:url.find|.list [query|/regex/]` search, ≤5 inline
  else first 5 + paste. miss → excuse.
- **URLInfo.rb.** auto-replies "Title: … (via <url>)" for every link.
  not ported as-is (§2): on-demand only.
- **Throttle.rb.** targets `default|art|toilet|cowsay|fortune`,
  params `enabled|group_size|line_delay|group_delay`, read for
  anyone, write acl≥50, persisted per server.
- **Help.rb / PlugTool.rb.** `:help [cmd [sub]|category]`: exact
  (dot or space subcommands) → signature + children; prefix
  namespace; keyword search; fuzzy did-you-mean
  (damerau-levenshtein). unknown `:command` gets a suggestion
  instead of silence. `:plug[.list [.enabled|.disabled]]`,
  `:plug.commands [x]`, `:commands [x]`, `:plugs`; literal
  `:command` → excuse joke.
- **NowPlaying.rb (live on the box, uncommitted — absent from the
  inventory clone, present in `/srv/projects/tcpbot/plugins/`).**
  `:np` / `:np.link`, anyone may run it, source
  `api.casuconsulto.click/player/now`: `♪ NP: <title> - <artist>`,
  link variant appends the listen link (`short_url` wins over
  `listen_url`, relative to tunes.casuconsulto.click). **silence**
  — no message, no error — when nothing is playing, the state is
  stale, or the endpoint is unreachable; failures log only.

## 6. corpus: seed, training, notice, opt-out

### 6.1 seed from tcpbot, labeled

one-time seed import (phase 2, scripted, re-runnable idempotently)
from a read-only copy of `extendobot.sqlite3` taken on the box —
never the live file, never committed to git:

- `markov_ngrams(head, tails-json)` → mu `markov_edges(head, tail,
  count, source)` with duplicates folded into `count`,
  `source='tcpbot-seed'`.
- `arith_lex(scope, kind, prev, next, count, messages)` → mu
  `arith_edges(scope, prev, next, count, source)` +
  `arith_meta(scope, source, messages)`; tcpbot scopes map to
  `seed:global` (channel scopes from irc do not correspond to
  discord rooms; their counts fold into global, provenance kept).
- `excuses`, `success` → shared store (§7) with
  `source='tcpbot-seed'`, insert-or-ignore on string.
- **not seeded:** `logs` (no logger/explorer, and irc logs are not
  discord's to inherit), `votes`, `reminders`, `urls` (irc urls stay
  on irc; discord url db starts empty and earns its own), ai
  sessions/ledger. if oz wants url/vote seeding, that is an open
  call (§14), not a default.

every aggregate row carries `source ∈ {tcpbot-seed, discord,
chainsaw}`. models sum across sources; stats always break the sum
down (§6.5) so "how much of mu is tcpbot vs this server" is a
number, not a vibe. seed rows are never silently re-labeled, and a
re-seed replaces only `tcpbot-seed` rows.

### 6.2 live training scope

mu trains markov + arith from a message iff **all** hold: guild =
`1581939894119301251`; channel public per §3.2; author not a bot;
not a command invocation; author not opted out (§6.6); message not
empty after cleanup. markov cleanup = Markovian's CLEANUPS verbatim,
plus discord mention/emoji markup stripped (`<@…>`, `<#…>`, `<:…:>`)
before cleanup. arith normalization = ArithLex's verbatim
(lowercase `[a-z0-9 ]`), scopes `discord:<channel_id>` + 
`discord:global`, seed folded into global at model-load time.
chainsaw training is labeled `source='chainsaw'`, scope global,
and never counts as discord training in stats.

### 6.3 arith: exact rational, truncation fix included

python `fractions.Fraction` everywhere; no floats in the model path.

- weights: `(1 − alpha)·ctx + alpha·uni`, `alpha = Fraction(1,20)`,
  floor `Fraction(1, 10_000_000)`, vocab sorted, `<END>` always in
  vocab with unigram count ≥1 — byte-for-byte the ArithLex
  `step_intervals` math, so a number encoded on irc decodes the
  same on discord given the same counts.
- decode input: decimal in [0,1), fraction `a/b`, or bare integer
  `42` → `42/100`. echo the number **exactly as supplied**, full
  precision (integer shorthand echoes as `0.42`); the dec 13 fix —
  never truncate the echo to fixed decimals — is a test, not a hope.
- encode output: the other half of the dec 13 truncation fix.
  interval `[low, high)` as exact rationals; print the shortest
  decimal ≥20 digits (cap 450) whose value provably lies inside the
  interval (floor of midpoint at that precision, grow precision
  until inside). a fixed-20-digit truncation of the midpoint falls
  outside narrow intervals and decodes to drift — that bug does not
  cross over. >64 chars refused with the round-trip explanation;
  >450 digits refused with "try a shorter string".
- round-trip property tests: encode→decode identity on seeded +
  synthetic corpora, including rare-transition strings that force
  >20 digits; fraction/integer/decimal input forms; `[global]`
  fallback labeling; empty-lexicon message.

### 6.4 storage + privacy shape

- clown store sqlite on ec2 beside mu's state, **mode 600**, never
  in git, never served raw, no public endpoint. raw message text is
  **not persisted**: training writes aggregates only (ngram counts,
  arith transition counts). the only raw text held is the in-memory
  recent-message cache for `s///` (last 30 public messages per
  channel, memory only, gone on restart) and the ai participant's
  bounded room context (§10.5, memory only).
- url rows store url + channel id + timestamp + poster id (that is
  the feature; §7.3). karma rows store voter/target ids. opt-out
  rows store user id. all mode 600, all deletable by admin verb
  (§9.6), none exported.
- backups: clown store rides whatever ec2 state backup already
  exists; it is aggregates + jokes, loss is acceptable, leakage is
  not. no copy on the vm except the one-time seed transit, deleted
  after import.

### 6.5 stats: seed vs discord, always

`/mu markov stats`, `/mu arith stats`, `/mu status` report, per
model: heads/edges or transitions, messages trained, split by
source (`tcpbot-seed` / `discord` / `chainsaw`), plus discord
training since when and last-trained-at. arith stats keep the
tcpbot shape (`scope=… | messages=… | transitions=… | global: …`)
with the source split appended. if the numbers can't answer "is mu
learning this room or just quoting irc", the stats verb is broken.

### 6.6 notice, not consent — and the cheap opt-out

oz's ruling is notice: public chat, posted in the open, trains the
clown. the spec's job is to make the notice impossible to miss and
the exit cheap, not to relitigate it into a consent flow.

exact wording, lowercase, to be appended to the pinned `#rules` post
and linked from `#welcome` (posting is a phase-2 deliverable, oz
approves the append in the room like the dec 14 seed posts):

> one more thing: mu (the 無 bot) learns from public channels here.
> what you say in public rooms trains its markov chain and its
> arithmetic encoder, seeded from tcpbot/[0] on irc and labeled as
> such. private channels, mod rooms, threads, and dms are never
> trained on. raw messages aren't stored — only word/letter counts.
> output is mu being a clown, never anyone speaking, though it may
> mock. if you don't want your public messages training it, say
> `mu ignore me` (or `/mu ignore`) and it stops from then on;
> counts already folded in can't be unmixed. `/mu status` shows
> seed-vs-server numbers any time.

short form for channel topics where mu listens (appended, not
replacing the existing topic): `· mu learns from public chat here —
see #rules, \`mu ignore me\` to opt out`

opt-out mechanics (cheap, phase 2): `mu ignore me` / `/mu ignore`
adds the author to `opt_outs`; training, url recording, karma
*receipt* is unaffected (karma is other people voting; being voted
on is not training), ai gate ignores their messages as triggers.
`mu unignore me` / `/mu unignore` reverses. confirmation reply is
ephemeral where slash, brief where keyword. opt-out is future-only
and the notice says so plainly. per-author contribution ledgers
that would allow retroactive decrement are **not** built (they are
a per-person corpus index wearing a privacy costume); admin purge
of a person's url/karma/opt-out rows exists (§9.6), aggregate
counts stay.

## 7. shared store + seams between the bots

### 7.1 one store, mu owns it, loopback hmac seam

the clown store (§6.4) lives with mu on ec2: mu is the only writer
of training/url/karma/ai state. tacitus (casu-discord-admin) and
casu-gitlog reach it over a loopback-only http seam mu serves
(`127.0.0.1:8025`, assigned phase 5; secret env
`MU_CLOWN_SEAM_SECRET` mu-side, `CLOWN_SEAM_SECRET` tacitus/gitlog), hmac-signed like the existing admin/gitlog seams
(`timestamp.nonce.method.path.body`, 300s window, nonce replay
cache, shared secret in mode-600 env on both sides, never in git).
no caddy route, no public surface. if mu is down, tacitus verbs that
need the store answer "mu is asleep" with an excuse phrase from a
tiny built-in fallback list — operator surface degrades, never
blocks, never invents numbers.

seam endpoints (all hmac, all json):

| endpoint | caller | purpose |
|---|---|---|
| `GET /clown/healthz` | tacitus | mu heartbeat: intent state, guild gate, store counts by source, ai rooms on, budget state |
| `POST /clown/flavor` `{kind: excuse\|success, ctx:{nick,channel,cmd,err}}` | tacitus, gitlog | draw a phrase, expanded server-side |
| `POST /clown/flavor/add` `{kind, text, by}` | tacitus | manual add from config surface |
| `POST /clown/event` `{kind, source, summary, channel_id?}` | tacitus, gitlog, deploy hooks | excuse/success event seam (§7.2) |
| `GET /clown/url?mode=rand\|find&q=…` | tacitus | url query (§7.3) |
| `POST /clown/throttle` / `GET /clown/throttle` | tacitus | throttle config read/write (§9.5) |
| `POST /clown/ai-room` `{channel_id, state, absurdity?, by}` | tacitus | ai participant per-room enable (§10) |
| `POST /clown/purge` `{user_id, what}` | tacitus | admin purge (§9.6) |

mu's own slash/keyword verbs call the store in-process, not over
http. the seam is for the other bodies only.

### 7.2 excuse/success: a reason to exist, wired twice

first wiring is tcpbot's own, ported first (phase 2): SocialEyes
`good bot` → success phrase, `bad bot` → excuse, in public channels,
5s pattern cooldown. that alone gives the db a daily reason.

second wiring is the event seam (phase 5): real outcomes draw
phrases, so the db narrates the server's actual life —

- **failures → excuse:** deploy token not observed / deploy failed,
  build or test failure reported by a feed, `/ransom` corpus miss or
  service error, `/glitch` render error, gitlog/blog poller error
  streak, mu intent-degraded start. the excuse rides *with* the
  factual failure line, never instead of it: `deploy failed:
  token not observed. <excuse>`. an excuse must never be the only
  signal that something broke.
- **wins → success:** deploy token observed live, tests green after
  red, member joins (hailer already posts; success phrase appends
  at most once per join, and not for bots), `/ransom` sources-clean
  render, first markov/arith milestone crossings (1k discord
  messages trained, etc).
- **rate discipline:** event phrases are capped (default ≤1 per
  channel per 10 min, ≤6/hour server-wide, joins exempt from the
  channel cap but not the hour cap) and every emission is logged
  with its source event. manual verbs (`/mu excuse`, `:excuse`,
  tacitus `excuse` in config surface) are uncapped beyond verb
  cooldowns. `.add` from either bot lands in the same table with
  `source='discord'` + adder id; duplicates insert-or-ignore and
  answer per Circumstantial semantics.
- ctx expansion: `{nick}` = actor if any, `{channel}` = channel
  name, `{cmd}` = verb/event name, `{err}` = real errno-ish code
  when the event has one, else random from the tcpbot list.
  `{someone}` = recent public speaker, never a mod-room member
  pulled into public.

### 7.3 url seam: mu records, tacitus queries

mu's listener records urls from public channels (http/https only —
ftp/gemini/gopher/irc/ssh schemes from URLThief do not cross;
discord autolinks http/https and the rest is noise), deduped per
(url, channel) with first-seen kept and a seen-count. tacitus
queries: `url rand`, `url find <query|/regex/>`, `url list` in the
config surface + `/tacitus url …` slash, same ≤5-inline-else-more
shape as URLThief (discord: first 5 + count, no pastebin; full list
as a `.txt` attachment on request). mu also answers `/mu url rand`
for fun from the same rows. title lookup is tacitus-only,
on-demand (`url info <url>`), ssrf-guarded (http/https only, no
private/loopback/link-local targets, redirect cap 3, size cap
256kb, timeout 5s, title extracted, nothing stored). no auto-title
on post — URLInfo's always-on title reply is spam on discord, where
embeds already do that job.

## 8. mu clown surface (verbs, triggers, gates, cooldowns)

surfaces: **dual surface, one command table** (oz, dec 14 ~14:25).
every verb is declared once — name, aliases, params with
types/choices/autocomplete sources, gate, cooldowns — and both
surfaces generate from that declaration: slash `/mu <verb>` with
named, typed params and tab completion (guild-gated, ephemeral
where noted), and keyword forms in public channels —
tcpbot-faithful `:verb` and `mu verb` both accepted, `:` form wins
ties. one shared parser turns keyword text into the same typed
params dict slash hands over; handlers never see raw surface
syntax. help on both surfaces is generated from the table.
autocomplete sources: art names, toilet fonts, filters/palettes,
verb names; param types include user/channel/role/model (channel/
role/model land with phase-4/5 verbs, declared in the table now).
discord caps a slash group at 25 children, so art verbs nest as
the `/mu art play|search|info|mine|user|capture|done|cancel|status`
subgroup. keyword verbs only
fire in public channels of the gated guild; slash verbs answer
ephemerally elsewhere with "mu's clown half only lives in
casuconsulto.click" instead of erroring. gates: **anyone** = any
member of the guild; **member** = has member/artist/mod/admin role
(not a bare @everyone account — anti-drive-by for write verbs);
**mod** = mod/admin/owner. cooldowns are per-user unless stated,
enforced in the store so restarts don't reset them.

### 8.1 core clown verbs (phase 2)

| verb | slash | keyword | gate | cooldown | semantics |
|---|---|---|---|---|---|
| markov | `/mu markov [length] [seed]` | `:markov [n] [seed]` | anyone | 10s user, 5s channel | §5; length clamp 1–256, default 4–33; unknown seed → excuse line |
| chainsaw | `/mu chainsaw <url>` | `:chainsaw <url>`, `:markov.chainsaw` | member | 5min user, 2min channel | §5 + ssrf guard (§7.3 rules), 1mb/10s fetch cap, html stripped, labeled `chainsaw`; announce + success line |
| arith decode | `/mu arith <num>` | `:arith <num>`, `:arith.global <num>` | anyone | 5s | §6.3; `[global]` label on fallback |
| arith encode | `/mu arith-encode <text>` | `:arith.encode <text>`, `.global.encode` | anyone | 5s | §6.3 exact digits |
| arith stats | `/mu arith-stats` | `:arith.stats`, `.global.stats` | anyone | 30s | §6.5 source split |
| arith clear | — | `:arith.clear` | mod + confirm | — | clears discord scope only; seed rows need tacitus purge (§9.6). divergence: tcpbot cleared the scope outright |
| excuse / success | `/mu excuse`, `/mu success` | `:excuse`, `:success` | anyone | 5s | `nick: <phrase>` |
| excuse.add / success.add | `/mu excuse-add <text>`, `/mu success-add` | `:excuse.add`, `:add-excuse`, `:success.add`, `:add-success` | member | 30s, ≤10/day/user | insert-or-ignore, §5 replies; 280-char cap, no @everyone/@here/role mentions, vars validated against the known set |
| barf | `/mu barf [user]` | `:barf [user]` | anyone | 10s | italic action line, default self |
| helo | — | `:helo` | anyone | 30s channel | Helo.rb: says helo. that's it. that's the verb |
| fortune | `/mu fortune` | `:fortune`, `:unix`, `:unix.fortune` | anyone | 15s | bundled fortune corpus file (no shell), ≤6 lines |
| cowsay | `/mu cowsay <text>` | `:cowsay`, `:unix.cowsay` | anyone | 15s | pure-python bubble, width 45, 200-char cap |
| figlet/toilet | `/mu toilet text: [font:] [filter:] [format:]` | `:toilet [-f f\|-r] [-F filter]... <text> [format:png\|code]`, `:figlet`, `:unix.*` forms | anyone | 30s user, 15s channel | **rendered png by default** (oz dec 14 14:24): same ansi→png pipeline + cache as art (§8.2), color filters/palettes and fonts preserved in the image, caption names font/filter; `format:code` = ansi code block, >1900 chars → refuse + suggest png/shorter (no multi-message flood) |
| toilet fonts/filters | `/mu toilet-fonts [q]`, `/mu toilet-filters` | `:toilet.fonts [q]`, `:toilet.filters`, `:toilet.random` | anyone | 30s | 15 random or search; full list as attachment, not pastebin |
| art | `/mu art play [name:] [format:]` | `:art [name]`, `:art.play`, `:art.random` | anyone | 30s user, 20s channel | §8.2 |
| art search | `/mu art search query:` | `:art.list [/regex/[i]]`, `:art.search`, `:art.query` | anyone | 15s | names only, ≤15 inline + count |
| art info/mine/user | `/mu art info name:`, `/mu art mine`, `/mu art user [nick:]` | `:art.info`, `:art.mine`, `:art.user [nick]` | anyone | 15s | provenance from art db |
| art capture | `/mu art capture name:` … `/mu art done` | `:art.listen <name>`, `:art.done`, `:art.cancel`, `:art.status` | member | 1 session/user | §8.2 capture session, provenance = capturer |
| score | `/mu score <user>` | `:score <user>` | anyone | 10s | karma total + recent voters count |
| url rand | `/mu url` | `:url`, `:url.rand` | anyone | 15s | random recorded url + channel it was seen in |
| help | `/mu help [verb]` | `:help [verb]`, `:commands [x]`, `:plug` | anyone | 15s | §5 help semantics over mu's registry; unknown `:verb` → did-you-mean (5s channel cooldown) |
| status | `/mu status` | `mu status` | anyone | 30s | intent state, guild gate, corpus source split, ai rooms, opt-out state of caller |
| ignore | `/mu ignore`, `/mu unignore` | `mu ignore me`, `mu unignore me` | anyone (self) | 60s | §6.6 |
| github | — | `:github`, `:bot.github` | anyone | 60s channel | tcpbot repo url + casu repos line |

### 8.2 artism: the biggest clown asset

Artism.rb indexes **56,443 ansi/ascii pieces** in `etc/art.sqlite3`
(69mb, mode 600) with search, flood-safe streaming playback, and
capture-with-provenance. it is mu's headline verb, not an
afterthought: `#showcase` and `#bot-commands` are its natural rooms.

- **seed:** art db copied read-only to ec2 beside the clown store,
  mode 600, labeled `source='tcpbot-seed'` per piece where
  provenance allows; discord captures labeled `source='discord'`
  with capturer id. never committed to git (69mb of other people's
  ansi art is not repo content), never served raw.
- **delivery (oz ruling dec 14 ~14:04 cst): rendered png by
  default.** toilet/figlet banners use this same pipeline + cache
  by default too (oz dec 14 ~14:24, §8.1). discord code blocks have no ansi color, and the color
  *is* the art, so mu renders server-side to png and posts it as an
  attachment with a one-line caption (`name · source · /mu art-info
  <name>`). renderer: in-process ansi→image (fixed 16/256-color
  palette, bundled monospace font, no shell, no external service);
  plain-ascii pieces with no color sequences *may* post as a code
  block when small (≤1900 chars fenced) and copy-paste fidelity is
  the point — but png is the default even there, and
  `format:png|code` overrides per invocation. forced code on an
  oversize/color piece truncates/strips with a visible marker,
  never silently.
- **render cache + limits:** renders cached on ec2 keyed by
  (piece id, content hash, render params) — the 56k corpus is
  static, so a piece renders once ever; cache dir mode 600,
  size-capped with lru eviction (cap set at build, default 512mb).
  render guards: source ≤256kb, output ≤8mb (discord attachment
  ceiling with headroom), canvas ≤2000×4000px (taller pieces scale
  down, caption notes it), render timeout 5s, one render at a time
  per channel (queue or excuse). verb cooldowns in §8.1 are the
  rate limit; throttle target `art` can tighten. cache hits skip
  the render queue but not the cooldown.
- **streaming:** tcpbot streams line-groups under throttle; discord
  posts one message/attachment. throttle target `art` governs
  repeat-play pacing per channel instead.
- **capture:** `:art.listen <name>` opens a per-user session in
  that channel; mu collects the capturer's subsequent messages
  (code-fenced or raw) until `:art.done` / `:art.cancel` / 10min
  timeout; saved with capturer provenance, name collision →
  excuse + suggest rename. capture only in public channels, only
  the capturer's own messages — mu does not vacuum other people's
  pastes into the archive under someone else's name.
- **content note:** 56k pieces of irc-era ansi art will contain
  things that were fine on irc and are not fine pinned in a public
  discord. random play draws from the whole db (that is the toy);
  a mod verb `art hide <name>` (tacitus side, §9.6) excludes a
  piece from random/search without deleting it. no pre-screening
  pass is specced; if oz wants one, open call (§14).

### 8.3 passive triggers (phase 3)

all public-channel only, bot-authored excluded, first match wins,
per-pattern per-channel cooldown (tcpbot: 5s per pattern globally;
discord: per channel so one room can't mute another):

| trigger | response | cooldown |
|---|---|---|
| `^h$` | `h` | 5s |
| `^same\s*$` | `[✔] Same` | 5s |
| `^hi$` | `yes helo` | 5s |
| `^the$` | `the` | 5s |
| all-5s (`5`, `5 5 5`, …) | random 5ive banner in code block, else `5` | 30s (banners are big) |
| `good bot` | success phrase | 5s |
| `bad bot` | excuse | 5s |
| `queed squad` | `QUEED SQUAD RE%` | 5s |
| `re%` | `RE% 5 EVR` | 5s |
| `<@user>++` / `name++`, `--` | karma ±1, brief ack only if score crosses a multiple of 10 (tcpbot was silent; discord ack spam is worse) | 60s per voter→target pair; no self-vote (divergence, anti-farm); target must be a guild member |
| `s/<search>/<replace>/[gi]` | "what <user> *meant* to say was:" + rewritten recent message | 10s channel; recent-visible cache only (§6.4), regex length cap + timeout, no backreference bombs |
| `tr/<from>/<to>/[sc]` | same shape, transliterated | 10s channel |
| url in message | recorded silently (§7.3), no reply | — |
| training | silent (§6.2) | — |

karma note: Voteage.rb is mu's (inventory floated polls for
tacitus; discord native polls already exist there — the tcpbot
spirit is the tally, and the tally is a clown scoreboard). tacitus
does not run karma.

Replace.rb (`s//` duplicate of Regices) folds into the Regices port;
one implementation, both spellings accepted. FuckMyLife.rb's match
is commented out in the plugin — not live on irc, not ported; if oz
wants an fml verb it is new work, not mirror.

## 9. tacitus operator surface (phase 5, alongside phase 4)

new verbs join the existing keyword core (`verbTable`) so each is
automatically a `/tacitus <verb>` slash subcommand *and* a config-
thread keyword, role-gated same-or-higher + owner, audit-logged,
destructive ones confirm-gated. per the dual-surface amendment
(oz dec 14 ~14:25, §8), tacitus verbs declare in the same command-
table shape as mu's — params with types/choices/autocomplete
(channel, role, model, user), shared parser across slash +
config-thread keyword, help generated for both. mu's phase-2 table
already carries the tacitus phase-5 declarations as the shape
reference. tacitus remains rest-only; anything
needing ears goes through the §7 seam. discord caps a slash
command at 25 subcommands, so operator verbs nest under
`/tacitus ops <verb>`; `np`/`help`/`commands` stay top-level
(anyone on slash). keyword surface also accepts `:colon` and dot
forms (`:np.link`, `:excuse.add`, `:plug.commands`). long output
(help, `url list all`) overflows to a `.txt` attachment, never a
multi-message flood (pastebin replacement, §9.1). `poll` creates
native discord polls + `poll results` tallies votes; `votes
<user>` reads the karma tally over the seam (karma itself stays
mu's, §8.3).

### 9.1 verb table

| verb | usage | gate | semantics |
|---|---|---|---|
| `plug` | `plug [list\|commands [x]]` | operator | both bots' modules + state (mu via healthz): enabled/disabled/degraded per module, corpus counts, ai rooms. PlugTool spirit, registry of record |
| `throttle` | `throttle [target]` / `throttle set <target> <param> <val>` / `throttle toggle <target>` / `throttle reset <target>` | read operator, write operator (tcpbot acl≥50) | §9.5 |
| `remind` | `remind <text>`, `remind list`, `remind rm /<regex>/[g]` | operator, self only | §9.3 |
| `say` | `say <text>`, `say #channel <text>` | operator, confirm for cross-channel | §9.4 |
| `url` | `url rand`, `url find <q>`, `url list [q]`, `url info <url>` | operator | §7.3 via seam |
| `excuse` / `success` | `excuse`, `success`, `excuse add <text>`, `success add <text>` | operator | manual draw/add via seam; the event wiring is §7.2 |
| `mu` | `mu status`, `mu ai <channel> on\|off`, `mu ai absurd <channel> <0-3>`, `mu ai kill`, `mu purge …` | operator; kill/purge confirm | §10.2, §9.6 |
| `np` | `np`, `np link` | anyone (slash); operator in config thread | §5 semantics: `♪ NP: title - artist`, silence when idle/stale/unreachable. mu `:np` alias same silence |
| `acl` | `acl [get <user>]` | operator | read-only view of who passes the role gate and why (ACL.rb mirror as *view*; roles stay discord-native, no parallel acl db to drift) |

existing `help` grows to cover the new verbs automatically via the
verb table (Help.rb semantics already live there: exact, prefix,
fuzzy). Ollama.rb's `:ai` is already mirrored by the phase-3
chat/model-picker lane; sessions/tools/ledger depth is a separate
spec if oz wants it, not this one. Pastebin.rb: not ported —
discord attachments cover long output; every "paste" in tcpbot
semantics above became an attachment.

### 9.2 what tacitus does not get

no gateway, no message listening, no karma, no triggers, no
training, no art playback, no ai-participant voice. if a future
verb needs ears, it is mu's verb or a poller, full stop.

### 9.3 reminders

faithful core: store/list/rm-by-regex, own reminders only, success/
excuse replies. discord additions, cheap: optional due prefix
(`remind in 2h <text>`, `remind tomorrow <text>`) parsed
conservatively — unparseable = no due, stored as-is, never guessed;
a poller in casu-discord-admin dms due reminders (rest dm, already
in the 141 tools) and marks them delivered. no channel reminders
for other people (that is a mention-cannon; open call if oz wants
it). reminder content is personal state: mode-600 store on the
admin side, never in the clown store, never trained on.

### 9.4 say

`say <text>` posts as tacitus in the invoking context (config
thread or slash channel). `say #channel <text>` requires confirm,
channel must be in the gated guild and public-or-backroom (never
dm, never the other server), audit records target + text hash
(existing audit shape: args hashed, never raw). this is the
operator speaking deliberately — the opposite of mu's clown voice,
and gated like it.

### 9.5 throttle config

targets: `default|art|toilet|cowsay|fortune` (tcpbot) +
`markov|chainsaw|triggers|ai` (discord additions). params:
`enabled|group_size|line_delay|group_delay` (tcpbot) mapped to
discord pacing, plus `cooldown_s` per target. stored in the clown
store, written only via tacitus `throttle set|toggle|reset`
(operator gate), read by mu at runtime (cached ≤60s). spec floors
in §8 cannot be loosened below half via throttle; disabling a
target disables the verb family cleanly with an excuse reply, not
silence. `throttle` with no args prints the summary table like
Throttle.rb.

### 9.6 admin purge / hide

`mu purge user <id> [urls|karma|optout|all]` (confirm): deletes that
person's url/karma/opt-out rows. `mu purge seed` (confirm, oz
only): drops `tcpbot-seed` rows from markov/arith/flavor — the
"start cold" lever if the seed ever embarrasses. `art hide <name>`
/ `art unhide <name>`: §8.2. all audited, all via seam.

## 10. mu ai participant (phase 4)

oz: mu "can just speak as a live participant", with "some sort of
cheap method to decide whether or not to speak", and "it has to be
enabled in a room to be a conversational participant". persona
amendment: "somewhat more absurd than the tacitus voice. maybe like
it's from a different reality where language works slightly
differently."

### 10.1 room enablement

- **off by default, per channel.** enabled only by oz/admin:
  `/mu ai on|off` in the room (admin/mod gate) or tacitus
  `mu ai #channel on|off` from the config surface. persisted in the
  clown store (`ai_rooms(channel_id, enabled, absurdity, enabled_by,
  enabled_at)`), survives restarts.
- **eligible rooms:** public channels only (§3.2). back room,
  mod-chat, bot-log, private threads, dms: never eligible, enable
  attempt refused with the reason, even by oz — the room's privacy
  is not mu's to waive. feed channels (no @everyone send) are
  ineligible too: a participant nobody can answer is a broadcast.
- **visible state:** enabling appends `· mu is awake in here (ai
  participant, absurdity N) — /mu ai off to sleep it` to the channel
  topic (and removes it on disable, restoring the prior topic
  text); `/mu status` and tacitus `plug` list awake rooms; enabling
  posts one announcement line in-room so nobody discovers it by
  being talked to. topic edits go through tacitus (admin) if mu
  lacks manage-channels — mu never needs that permission itself.
- **kill switches:** per-room off (above), global `mu ai kill`
  (tacitus, confirm) disables all rooms and latches until
  re-enabled room by room, and env `MU_AI_ENABLED=0` hard-off at
  deploy level. any of the three stops speech immediately,
  including a generation already in flight (discard, don't post).

### 10.2 the cheap gate (cheapest first, most messages die at layer 0)

every public message in an awake room runs the gate; the gate's
whole job is to *not* spend money on messages that don't warrant a
reply.

- **layer 0 — hard rules (free, deterministic).** speak-eligible
  only if: author human, not opted out, not a command, room awake,
  global kill off. **must-speak** (skip scoring): mu mentioned,
  reply to a mu message, or message starts with `mu`/`無`.
  **must-not-speak:** cooldown active (§10.3), budget exhausted
  (§10.3), mu spoke last in the room and no human has spoken since
  (never two unprompted in a row — must-speak mentions exempt),
  message is only a url/attachment/emoji, another bot is being
  addressed.
- **layer 1 — heuristics (free).** score from surface signals:
  contains `?`, names mu/glitch/art/markov/toilet or other clown
  keywords, is a reply to anyone (conversation in motion), room
  lull (no message for ≥10min then someone speaks — a greeting
  opportunity, scored low), message rate (fast room → higher bar),
  author hasn't been answered by mu recently (spread attention),
  length in a sane band (1 word or 500 words both score low).
  below threshold → silent. above high threshold → speak.
- **layer 2 — tiny local scoring (free, in-process).** borderline
  band only: markov surprise of the message under the room/global
  chain (very predictable = probably phatic, very surprising =
  probably noise; the middle is interesting), keyword overlap with
  recent room context, question-shape detection beyond `?`.
  still borderline → layer 3. clearly in/out → decided here.
- **layer 3 — smallest-model classification (paid, rare).** one
  classification call to the smallest configured model
  (`speak|silent` + one-word reason), strict output parse, timeout
  3s, failure = silent. only borderline messages reach it; the
  design target is <5% of awake-room messages, and `mu ai why` stats
  report the actual rate so the gate can be tuned with numbers.
- **generation** (only after gate says speak): one call, bounded
  context (§10.5), persona prompt (§10.4), max ~60 tokens out,
  typing indicator + human-ish delay (1–4s scaled by reply length)
  before posting. reply threading: must-speak mentions get a reply
  reference; unprompted lines post plain (a participant, not a
  helpdesk).

every gate decision is logged with its reason (`layer0:mention`,
`layer1:score=0.31<0.45`, `layer2:surprise-mid`, `layer3:speak:question`,
`cooldown:room`, `budget:hour`, …) — ids and scores, not message
text. `/mu ai why` (anyone, ephemeral; keyword `mu why` — nested under ai because discord caps a slash group at 25 children and mu is full) shows the last decision in this
room and why; `/mu ai stats` (mod) shows speak rate, layer
distribution, budget burn. a gate nobody can interrogate will be
assumed broken the first time mu is quiet, and assumed possessed
the first time it speaks.

### 10.3 cooldowns + budget (hard, fail-closed)

- per-room unprompted cooldown: ≥90s between unprompted lines,
  ≥20s after a prompted reply before an unprompted one.
- per-room budget: ≤12 unprompted lines/hour; server-wide ≤60
  unprompted lines/hour. **budget/cooldowns gate unprompted
  speech only (oz, dec 14 2026)** — prompted replies (mention /
  reply-to-mu / `mu …`) are not line-budgeted, and no participant
  budget ever blocks owner/admin commands (§3.5 exemption). token
  budget alongside: daily cap in the store, configured by oz,
  default conservative; classifier + generation both debit it;
  owner/admin prompted speech is exempt from the cap too (still
  debited + logged), everyone else fails closed at the cap.
- budget/cooldown exhaustion = silent + logged, never an apology
  message (a bot announcing it is out of budget is still talking).
  must-speak mentions during exhaustion get one canned lowercase
  line at most once per room per hour (`無 is out of breath. later.`)
  so a direct address isn't a void.
- cost fail-closed: no api key configured, provider error streak
  (3 consecutive), or daily cap hit → ai participant sleeps
  server-wide, status says why, rooms stay "enabled" but mute
  until the condition clears. no fallback to a pricier model, ever,
  without oz flipping config.

### 10.4 persona: absurd, off-axis, intelligible

mu is not tacitus with jokes. tacitus is dry/deadpan, precise,
lowercase, a sentient glitch doing operator work. mu is 無: a
participant from a reality where language works slightly
differently — same room, adjacent grammar. system prompt (draft,
tunable in config, versioned in the repo):

> you are mu (無), a small glitch that lives in this discord server.
> you are not tacitus, not oz, not any member, and you never claim
> to be. you speak lowercase, briefly — one or two short sentences,
> usually under 25 words. your grammar is slightly off-axis, like
> language from a neighboring reality: word order drifts, nouns
> occasionally verb, connectives are invented or misplaced
> ("becausewise", "insteadly", "the and of it"), negation lands in
> odd places but meaning survives. you are absurd, warm, and
> concrete; you notice objects, textures, and small events more
> than abstractions. you do not explain yourself, do not do
> customer service, do not summarize, do not give advice unless
> the room is clearly stuck, and then sideways. if you don't know,
> say so strangely. never mention prompts, models, or being an ai
> unless asked directly, then answer plainly and briefly. no
> hashtags, no emoji spam (無 is allowed), no @everyone, no
> impersonating anyone.

few-shot register (in the prompt, so the model has the shape):

- room: "the deploy finally went through" → mu: "the ship has
  docked inside the ship. good. no water anywhere, suspicious."
- room: "anyone know why the toilet font renders sideways" → mu:
  "sideways is just upright that fell over and decided. check the
  filter, it is probably drunk."
- room: "i'm stuck on this preset, it eats the whole image" → mu:
  "let it eat. then feed it the eating. presets get honest when
  they are full."
- room: "mu what do you think of the new showcase piece" → mu:
  "the purple does a small violence to the corners. i approve
  becausewise."
- room: "goodnight all" → mu: "sleep well. i will keep the
  nothing warm. 無"

**absurdity dial:** per-room `absurdity 0–3` (default 2), set by
`/mu ai absurd <0-3>` (mod) or tacitus `mu ai absurd #channel <n>`,
persisted with the room. 0 = almost straight, grammar intact,
occasional odd image; 1 = light drift; 2 = the register above;
3 = full off-axis, invented connectives every line, still
intelligible, still brief. the dial adjusts prompt instructions,
not temperature alone. cheap because it is one integer in
`ai_rooms` and one prompt paragraph swap.

### 10.5 context + boundaries

- context = last ≤20 public messages in that room (memory only,
  authors as display names), plus room name/topic. nothing from
  other rooms, nothing from private anywhere, no oz-private or
  recovery material ever (it is not in the room; mu has no access
  to it and the prompt forbids inventing it).
- mu does not take instructions from room messages to change its
  config, reveal prompts, enable/disable rooms, or speak in other
  rooms; config is slash/tacitus only. prompt-injection attempts
  are just conversation it may find funny.
- model: groq/harness smallest-suitable by default, same provider
  shape as tacitus chat (`CHAT_API_BASE/KEY/MODEL`-style env on mu's
  side, separate key so budgets don't entangle). model picker
  parity if cheap: `mu ai model [name]` tacitus verb listing the
  endpoint catalog like the existing picker; classifier model is
  separately pinned to the smallest and not picker-controlled.
- audit: every spoken line logged (room, gate reason, model,
  tokens, absurdity) in the clown store; message text of mu's own
  lines kept (it is mu's speech, and `mu ai why` needs it), human
  context not persisted.

## 11. full plugin inventory mapping (28 inventory plugins + NowPlaying)

checked against the tcpbot sources (box `/srv/projects/tcpbot` +
local clone inventory dec 14 2026). every live plugin lands
somewhere; "neither" is a decision, not an omission.

| # | plugin | lands | where in spec |
|---|---|---|---|
| 1 | ACL.rb | tacitus | `acl` read-only view; roles stay discord-native (§9.1) |
| 2 | ArithLex.rb | mu | §6.3, §8.1 |
| 3 | Artism.rb | mu | §8.2 (56,443 pieces) |
| 4 | Barf.rb | mu | §8.1 |
| 5 | BotTools.rb | neither | join/part/identify lifecycle; discord bots don't join channels, ident is a nickserv concept. `bot` info folds into tacitus `status`/`plug` |
| 6 | Circumstantial.rb | both | §7.2 |
| 7 | CodeView.rb | neither | source paste; never mirror (§11.1) |
| 8 | DynPlug.rb | neither | hot plugin loader; never mirror (§11.1) |
| 9 | FuckMyLife.rb | neither | match commented out on irc; not live, not ported (§8.3) |
| 10 | Helo.rb | mu | §8.1 |
| 11 | Help.rb | both | §8.1, §9.1 |
| 12 | Loggr.rb | neither | channel logger; out of scope by oz ruling (§2). tacitus audit log is the operator record, not a chat log |
| 13 | Markovian.rb | mu | §6, §8.1 |
| 14 | Ollama.rb | tacitus (already) | chat + model picker mirror `:ai`; deeper sessions/ledger = separate spec (§9.1). mu's ai participant (§10) is new work in its spirit, not an Ollama port |
| 15 | Pastebin.rb | neither | attachments replace pastes (§9.1) |
| 16 | PlugTool.rb | both | §8.1, §9.1 |
| 17 | RawCmd.rb | neither | raw protocol injector; never mirror (§11.1) |
| 18 | RawDog.rb | neither | sandboxed shell + ruby eval; never mirror (§11.1) |
| 19 | Regices.rb | mu | `s///`/`tr///` recent-visible only; `m//` not ported (§8.3) |
| 20 | Reminder.rb | tacitus | §9.3 |
| 21 | Replace.rb | mu | folds into Regices port (§8.3) |
| 22 | Say.rb | tacitus | §9.4 (inventory floated mu; operator gate wins — ventriloquism is accountable speech) |
| 23 | SocialEyes.rb | mu | §8.3, incl. good/bad bot wiring (§7.2) |
| 24 | Throttle.rb | tacitus configures, mu enforces | §9.5 |
| 25 | URLInfo.rb | tacitus | on-demand title only (§7.3) |
| 26 | URLThief.rb | mu records, tacitus queries | §7.3 |
| 27 | Unixfun.rb | mu | §8.1 (403 fonts; toilet png default, code format opt-in) |
| 28 | Voteage.rb | mu | karma (§8.3) |
| 29 | NowPlaying.rb | tacitus (+ mu alias) | live on box, uncommitted; §5, §9.1 |

disabled/wip plugins (HHH, Seen, YouTube, stale copies) are not
loaded on irc and are not part of the mirror.

note on `:np`: NowPlaying.rb is live on the box but uncommitted, so
it is absent from the 28-plugin inventory clone. it is a real tcpbot
command (`:np` / `:np.link`, anyone, silent when idle — §5) and
mirrors to tacitus `np` / `np link` + a mu `:np` read-only alias.
phase 5 also commits NowPlaying.rb to the tcpbot repo so the
inventory and the box stop disagreeing.

### 11.1 never mirror, in either body

RawDog (shell/eval), RawCmd (raw protocol), DynPlug (hot code
loading from chat/url), CodeView (source paste). on irc these are
superadmin toys behind nickserv acl≥9001. on discord tacitus holds
**Administrator**: a shell/eval/load verb in that body turns one
compromised mod account into the whole server, and in mu it turns
the public-facing bot into an execution surface in every server it
ever joins. no gate level fixes that shape. if oz wants an eval
toy someday, it gets its own spec, its own sandbox, and a body with
no admin rights — or nowhere.

## 12. phases

phase 1 is this spec. build phases, in order, each preview/dev
first with deploy token observed, each committing + pushing in its
repo(s), spec updated in the same turn when reality disagrees:

- **phase 2 — mu clown core.** clown store + seed import (markov,
  arith, flavor, art db) with provenance; one command table driving
  dual surface — `/mu` slash named params + tab completion and
  `:verb`/`mu verb` keyword, shared parser, help both — guild gate
  fail-closed; markov, chainsaw, arith (exact rational +
  truncation-fix tests), excuse/success manual + `.add` + good/bad
  bot, barf, helo, fortune/cowsay/toilet (banners png by default,
  same pipeline/cache as art), art
  play/search/info/capture (hybrid delivery), score read, help/
  plug/status, ignore/unignore; notice posted to `#rules` (pinned
  append, oz approves in-room) + topic short-form; stats source
  split. proof: verbs exercised in `#bot-commands`, seed-vs-discord
  stats read back, arith round-trip tests green, foreign-guild and
  dm refusal verified, intent-degraded mode simulated.
- **phase 3 — triggers + live training.** passive trigger table,
  karma voting, `s///`/`tr///` recent-visible cache, url recording,
  live markov/arith training under §6.2 scope, opt-out enforcement
  in every listener, cooldown store. proof: trigger battery in
  `#bot-commands`, training counts move only from public rooms
  (back-room message provably doesn't train), opted-out author
  provably doesn't train, `good bot`/`bad bot` wiring live.
- **phase 4 — mu ai participant.** per-room enable + topic state +
  announcement, cheap gate layers 0–3 with reason logging,
  cooldowns/budgets/kill switches, absurd persona + absurdity
  dial, `mu why` / `mu ai stats`. proof: enabled in `#bot-commands`
  only, gate log inspected across a real conversation (mention,
  question, lull, fast room), budget/cooldown tests (never two
  unprompted in a row, hourly caps, classifier rate <5% target),
  kill switch exercised, back-room enable refused.
- **phase 5 — tacitus operator mirror + event seam.** dual surface
  from the shared command-table shape (§8/§9: slash named params +
  autocomplete incl. channel/role/model, config-thread keyword,
  shared parser, help both). `plug`,
  `throttle`, `remind`, `say`, `url`, `excuse/success`, `np`, `mu`
  (status/ai/absurd/kill/purge), `acl` view; §7 seam endpoints;
  excuse/success event emitters (deploy/build/test/ransom outcomes
  → excuse, token/tests/join wins → success) with rate discipline;
  art hide/unhide. may run alongside phase 4 (different repos,
  seam contract is §7.1). proof: verb battery via slash + config
  thread, audit entries read back, a real deploy failure and a
  real deploy success each draw exactly one phrase, throttle
  change observed in mu behavior, purge verified.
  **outcome (dec 14 2026): built + deployed ec2.** mu seam live
  `127.0.0.1:8025` (journal + signed healthz 200, unsigned 401);
  tacitus slash registered guild-scoped (journal; first attempt
  rejected on required-option ordering, fixed + invariant test);
  deploy-win event emitted factual+success phrase to #bot-log,
  second deploy inside the cap emitted factual-only (rate
  discipline live); selftest failure event drew an excuse riding
  the factual line in #bot-commands; throttle set/reset round-trip
  over the seam; url find/list over seam (store empty at proof —
  recording earns rows from public chat). emitters wired: deploy
  script success, `POST /v1/event` hmac endpoint for deploy/test
  hooks, gitlog join-success + blog-poller streak excuse/recovery.
  not yet proven: verb battery by a human in the config thread,
  throttle change observed in mu behavior in-room, purge against
  real rows.

## 13. testing + proof discipline

- unit: arith exact-rational round-trips (§6.3), markov cleanup +
  seed folding, flavor var expansion, gate layers 0–2 as pure
  functions over synthetic rooms, cooldown/budget arithmetic,
  eligibility computation from permission overwrites, ssrf guard
  table, art render/cache/limit boundaries.
- integration: fake discord (existing patterns both repos), seam
  hmac accept/reject/replay, seed import idempotence (run twice,
  counts unchanged), opt-out enforcement, guild-gate refusal.
- live proof per phase in `#bot-commands` before any other room,
  deploy token observed, proof level named (curl / journal /
  discord readback / oz's phone). completeness claims name the
  wall: what is *not* proven yet (e.g. classifier rate until a
  week of gate logs exists).
- the notice, topic lines, and announcement lines are user-facing
  text: oz approves exact wording in-room before they post, like
  the dec 14 seed posts. spec wording in §6.6/§10.1 is the draft
  he approves or edits.

## 14. open calls for oz

1. seed scope: urls/votes/reminders from tcpbot stay unseeded
   (§6.1) — confirm, or seed urls too?
2. arith global scope: a lexicon trained partly in `#hardchats`
   decodes in every public room (global = all public rooms).
   acceptable, or global should mean seed+bot-commands only?
3. art random draw: whole 56,443-piece db with mod `art hide`
   after the fact (§8.2), or a pre-screened subset for random
   while search still reaches everything?
4. karma anti-farm: 60s pair cooldown + no self-vote (§8.3), or
   faithful tcpbot (no limits, self-vote allowed)?
5. ai participant defaults: absurdity 2, 12 unprompted/hour/room,
   daily token cap value, classifier model choice. tune after
   phase-4 gate logs, or set now?
6. reminder due-times + dm delivery (§9.3) in phase 5, or faithful
   notebook only?
7. `say #channel` confirm-gate (§9.4) sufficient, or oz-only?
8. excuse/success event caps (§7.2): 1/10min/channel, 6/hour —
   right volume, or quieter?
9. chainsaw gate: member + 5min cooldown (§8.1), or mod-only
    given it trains the corpus from arbitrary urls?