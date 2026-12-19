package main

// discord control/configuration surface, phase 1 (CONTROL-SPEC.md).
// one deterministic keyword core, two front doors: slash subcommands
// via http interactions (interactions.go) and a private config thread
// polled over rest (threadpoll.go). no llm; unknown input gets nearest
// matches + help, never a guess. every command role-gated per
// invocation and audit-logged into the existing hash chain.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultControlGuildID = "1581939894119301251" // casuconsulto.click
	defaultBotLogID       = "1581947259510325340" // back room #bot-log
	defaultAppID          = "1581938477883199589" // tacitus application
	lockDenyBits          = "377957124096"        // send/create-threads/send-in-threads
	confirmWindow         = 120 * time.Second
)

type controlConfig struct {
	guildID         string
	botLogID        string
	appID           string
	publicKeyHex    string
	gate            string // literal (default) | roles
	statePath       string
	gitlogURL       string
	controlSecret   string
	pollSecs        int
	gatewayEnabled  bool   // GATEWAY=off kill switch (gateway.go)
	gatewayURL      string // GATEWAY_URL override (tests)
	clownSeamURL    string // phase 5 mu seam (§7.1)
	clownSeamSecret string
	reminderPath    string
	npURL           string
	bidipoqoURL     string     // phase 2 ask lane (ask.go)
	bidipoqoToken   string     // machine bearer, never the passcode
	chat            chatConfig // phase 3 dialogue layer (chat.go)
}

func loadControlConfig() controlConfig {
	c := controlConfig{
		guildID:         envOr("CONTROL_GUILD_ID", defaultControlGuildID),
		botLogID:        envOr("CONTROL_BOT_LOG_ID", defaultBotLogID),
		appID:           envOr("DISCORD_APP_ID", defaultAppID),
		publicKeyHex:    strings.TrimSpace(os.Getenv("DISCORD_PUBLIC_KEY")),
		gate:            envOr("CONTROL_GATE", "literal"),
		statePath:       envOr("CONTROL_STATE_PATH", "state/control.json"),
		gitlogURL:       envOr("GITLOG_CONTROL_URL", "http://127.0.0.1:8024/control"),
		controlSecret:   os.Getenv("CONTROL_HMAC_SECRET"),
		pollSecs:        120,
		clownSeamURL:    envOr("CLOWN_SEAM_URL", "http://127.0.0.1:8025"),
		clownSeamSecret: os.Getenv("CLOWN_SEAM_SECRET"),
		reminderPath:    os.Getenv("REMINDER_PATH"),
		npURL:           envOr("NP_URL", "https://api.casuconsulto.click/player/now"),
		bidipoqoURL:     envOr("BIDIPOQO_URL", "http://127.0.0.1:8004"),
		bidipoqoToken:   os.Getenv("BIDIPOQO_SUBMIT_TOKEN"),
		chat:            loadChatConfig(),
	}
	switch strings.ToLower(os.Getenv("GATEWAY")) {
	case "off", "0", "false", "no":
		c.gatewayEnabled = false
	default:
		c.gatewayEnabled = true
	}
	c.gatewayURL = os.Getenv("GATEWAY_URL")
	if v := os.Getenv("CONTROL_POLL_SECS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 10 {
			c.pollSecs = n
		}
	}
	return c
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type invoker struct {
	userID    string
	username  string
	roleIDs   []string
	surface   string // slash | thread | channel
	channelID string // thread id on thread surface
	msgID     string // thread message id (token presentation cleanup)
}

type pendingConfirm struct {
	command  string   // exact keyword input to execute on confirm
	commands []string // phase 3 proposal: commands to execute in order
	summary  string
	expires  time.Time
}

type threadReg struct {
	ThreadID string          `json:"thread_id"`
	Cursor   string          `json:"cursor"`
	Seen     map[string]bool `json:"seen,omitempty"`
	// unix seconds of last empty-content diagnostic reply in this
	// thread; rate-limits the diagnostic (audit still records every
	// empty-content message).
	LastEmptyDiag int64 `json:"last_empty_diag,omitempty"`
}

type controlState struct {
	Threads   map[string]*threadReg `json:"threads"`              // user id -> reg
	Asks      map[string]*askRecord `json:"asks,omitempty"`       // job id -> ask (phase 2)
	ChatMode  map[string]bool       `json:"chat_mode,omitempty"`  // user id -> freeform routing (phase 3)
	ChatModel string                `json:"chat_model,omitempty"` // persisted model pick (model.go); empty = default
}

type controlCore struct {
	svc     *service
	cfg     controlConfig
	started time.Time

	mu               sync.Mutex
	pending          map[string]*pendingConfirm // user|surface -> pending
	rate             map[string][]time.Time
	verbCool         map[string]time.Time // per-verb cooldowns (phase 5)
	state            controlState
	processing       map[string]bool // in-flight config-thread claims (gateway+poller dedupe)
	gateway          *gatewayClient
	lastCultAudit    time.Time
	lastPublicDenial map[string]time.Time // any-channel denial audit throttle
	sigFails         int
	lastPoll         time.Time
	lastAskPoll      time.Time
	askMu            sync.Mutex // serializes ask check+submit+record

	chatMu   sync.Mutex
	sessions map[string]*tokenSession // memory-only token sessions (phase 3)
	history  map[string][]chatMsg     // memory-only dialogue history
	packsMu  sync.Mutex
	packs    packsCache
	modelsMu sync.Mutex
	models   modelsCache

	cacheMu    sync.Mutex
	cacheAt    time.Time
	roles      []guildRole
	ownerID    string
	botRolePos int
}

func newControlCore(svc *service, cfg controlConfig) *controlCore {
	c := &controlCore{
		svc: svc, cfg: cfg, started: time.Now(),
		pending: map[string]*pendingConfirm{},
		rate:    map[string][]time.Time{},
		state:   controlState{Threads: map[string]*threadReg{}, Asks: map[string]*askRecord{}},
	}
	c.gateway = newGatewayClient(c)
	if b, err := os.ReadFile(cfg.statePath); err == nil {
		_ = json.Unmarshal(b, &c.state)
		if c.state.Threads == nil {
			c.state.Threads = map[string]*threadReg{}
		}
		if c.state.Asks == nil {
			c.state.Asks = map[string]*askRecord{}
		}
	}
	return c
}

func (c *controlCore) saveStateLocked() {
	if c.cfg.statePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(c.cfg.statePath), 0o700)
	b, _ := json.MarshalIndent(c.state, "", "  ")
	tmp := c.cfg.statePath + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, c.cfg.statePath)
	}
}

func (c *controlCore) audit(inv invoker, verb, input string, status int, ok bool) {
	raw, _ := json.Marshal(map[string]string{
		"surface": inv.surface, "user": inv.userID, "verb": verb,
		"input": truncateRunes(input, 200),
	})
	c.svc.audit.recordActor("control:"+verb, "discord:"+inv.userID, raw, false, true, status, ok)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// --- role gate ---------------------------------------------------------------

// refreshCache loads roles + owner + bot role position (60s cache).
func (c *controlCore) refreshCache(ctx context.Context) error {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if time.Since(c.cacheAt) < 60*time.Second && c.roles != nil {
		return nil
	}
	roles, err := c.svc.fetchRoles(ctx, c.cfg.guildID)
	if err != nil {
		return err
	}
	raw, _, err := c.svc.discord.do(ctx, "GET", "/guilds/"+c.cfg.guildID, nil, "")
	if err != nil {
		return err
	}
	var g struct {
		OwnerID string `json:"owner_id"`
	}
	_ = json.Unmarshal(raw, &g)
	botPos := 2
	// bot member roles if readable; else the managed tacitus role.
	if raw, _, err := c.svc.discord.do(ctx, "GET",
		"/guilds/"+c.cfg.guildID+"/members/"+c.cfg.appID, nil, ""); err == nil {
		var m struct {
			Roles []string `json:"roles"`
		}
		if json.Unmarshal(raw, &m) == nil && len(m.Roles) > 0 {
			pos := map[string]int{}
			for _, r := range roles {
				pos[r.ID] = r.Position
			}
			botPos = 0
			for _, id := range m.Roles {
				if pos[id] > botPos {
					botPos = pos[id]
				}
			}
		}
	} else {
		for _, r := range roles {
			if r.Name == "tacitus" && r.Position > botPos {
				botPos = r.Position
			}
		}
	}
	c.roles, c.ownerID, c.botRolePos, c.cacheAt = roles, g.OwnerID, botPos, time.Now()
	return nil
}

// gateOK: literal same-or-higher (default) or admin/mod roles; owner
// always passes. checked per command, both surfaces.
func (c *controlCore) gateOK(ctx context.Context, inv invoker) (bool, error) {
	if err := c.refreshCache(ctx); err != nil {
		return false, err
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if inv.userID == c.ownerID {
		return true, nil
	}
	byID := map[string]guildRole{}
	for _, r := range c.roles {
		byID[r.ID] = r
	}
	if c.cfg.gate == "roles" {
		for _, id := range inv.roleIDs {
			if n := byID[id].Name; n == "admin" || n == "mod" {
				return true, nil
			}
		}
		return false, nil
	}
	highest := 0
	for _, id := range inv.roleIDs {
		if byID[id].Position > highest {
			highest = byID[id].Position
		}
	}
	return highest >= c.botRolePos, nil
}

func (c *controlCore) rateOK(userID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var kept []time.Time
	for _, t := range c.rate[userID] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 20 {
		c.rate[userID] = kept
		return false
	}
	c.rate[userID] = append(kept, now)
	return true
}

// --- parsing -----------------------------------------------------------------

// tokenize splits on whitespace, honoring "quoted strings".
func tokenize(input string) []string {
	var toks []string
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if cur.Len() > 0 {
			toks = append(toks, cur.String())
			cur.Reset()
		}
	}
	for _, r := range input {
		switch {
		case r == '"':
			inQuote = !inQuote
		case !inQuote && (r == ' ' || r == '\t'):
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return toks
}

type verbDef struct {
	name        string // keyword form, may be two words
	usage       string
	desc        string
	destructive bool
	slashName   string
	slashOpts   []slashOpt
}

type slashOpt struct {
	name     string
	desc     string
	typ      int // discord option type: 3 string, 7 channel, 8 role, 4 integer
	required bool
	choices  []string
}

var verbTable = []verbDef{
	{"help", "help [verb]", "verb list, or one verb's grammar", false, "help",
		[]slashOpt{{"verb", "verb to explain", 3, false, nil}}},
	{"status", "status", "feeds, hail, locks, uptime", false, "status", nil},
	{"lock", "lock #channel", "deny @everyone send/threads in a channel", false, "lock",
		[]slashOpt{{"channel", "channel to lock", 7, true, nil}}},
	{"unlock", "unlock #channel", "clear the @everyone lock overwrite", true, "unlock",
		[]slashOpt{{"channel", "channel to unlock", 7, true, nil}}},
	{"hail", "hail on|off", "join hailer enable/disable", false, "hail",
		[]slashOpt{{"state", "on or off", 3, true, []string{"on", "off"}}}},
	{"hail text", `hail text "template {user} ..."`, "set hail template (must contain {user})", false, "hail-text",
		[]slashOpt{{"template", "template containing {user}", 3, true, nil}}},
	{"feed", "feed blog|gitlog on|off", "feed enable/disable", false, "feed",
		[]slashOpt{{"name", "which feed", 3, true, []string{"blog", "gitlog"}},
			{"state", "on or off", 3, true, []string{"on", "off"}}}},
	{"slowmode", "slowmode #channel seconds", "set slowmode (0 = off)", false, "slowmode",
		[]slashOpt{{"channel", "channel", 7, true, nil}, {"seconds", "seconds, 0-21600", 4, true, nil}}},
	{"topic", `topic #channel "text"`, "set channel topic", false, "topic",
		[]slashOpt{{"channel", "channel", 7, true, nil}, {"text", "new topic", 3, true, nil}}},
	{"role color", "role color @role #rrggbb", "role color cosmetic", false, "role-color",
		[]slashOpt{{"role", "role", 8, true, nil}, {"color", "#rrggbb", 3, true, nil}}},
	{"role name", `role name @role "name"`, "role rename cosmetic", true, "role-name",
		[]slashOpt{{"role", "role", 8, true, nil}, {"name", "new name", 3, true, nil}}},
	{"ask tacitus", "ask tacitus <text>", "ask tacitus-the-agent via bidipoqo (slow lane, labeled reply)", false, "ask",
		[]slashOpt{{"text", "the question, verbatim (max 2000 chars)", 3, true, nil}}},
	{"chat", "chat <text> | chat on|off|status", "llm dialogue: proposes keyword commands, confirm executes", false, "chat",
		[]slashOpt{{"text", "freeform text, or on/off/status", 3, true, nil}}},
	{"model", "model [name|number|default]", "dialogue model picker: list, swap, or reset to default", false, "model",
		[]slashOpt{{"name", "model id, list number, or default (omit to list)", 3, false, nil}}},
	{"token", "token casu_tok_... | token status|off", "present an oz-issued token (private thread only, message deleted)", false, "token", nil},
	{"config", "config", "open your private config thread", false, "config", nil},
	{"close", "close", "archive this config thread (thread only)", false, "close", nil},
}

func lookupVerb(toks []string) (verbDef, []string, bool) {
	if len(toks) >= 2 {
		two := strings.ToLower(toks[0] + " " + toks[1])
		for _, v := range verbTable {
			if v.name == two {
				return v, toks[2:], true
			}
		}
	}
	if len(toks) >= 1 {
		one := strings.ToLower(toks[0])
		for _, v := range verbTable {
			if v.name == one {
				return v, toks[1:], true
			}
		}
	}
	return verbDef{}, nil, false
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := []int{i}
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur = append(cur, min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func suggestions(input string) []string {
	type scored struct {
		name string
		d    int
	}
	var out []scored
	for _, v := range verbTable {
		d := levenshtein(strings.ToLower(input), v.name)
		if d <= 3 || strings.HasPrefix(v.name, strings.ToLower(input)) {
			out = append(out, scored{v.name, d})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].d < out[j].d })
	names := []string{}
	for i, s := range out {
		if i >= 3 {
			break
		}
		names = append(names, s.name)
	}
	return names
}

// --- execution ---------------------------------------------------------------

type execResult struct {
	reply          string
	needsConfirm   bool
	confirmSummary string
}

// execute runs one keyword command. confirmed=true only via the
// confirm flow. gate + rate + audit wrap every path.
func (c *controlCore) execute(ctx context.Context, inv invoker, input string, confirmed bool) execResult {
	// "@tacitus help" is the workaround while MESSAGE_CONTENT intent
	// is off (mentions make content visible); strip the leading
	// mention so the command parses clean.
	input = normalizeMirrorInput(stripBotMention(input, c.cfg.appID))
	// token material never reaches audit/logs/echoes; the raw input is
	// used only to parse and (for the token verb) to verify.
	auditInput := redactTokenMaterial(input)
	toks := tokenize(input)
	if len(toks) == 0 {
		return execResult{reply: "empty command. `help` for verbs."}
	}
	// confirm keyword resolves a pending destructive action or llm
	// proposal (thread surface; slash uses a button, same store).
	if strings.ToLower(toks[0]) == "confirm" && len(toks) == 1 {
		return c.resolveConfirm(ctx, inv)
	}
	if strings.ToLower(toks[0]) == "decline" && len(toks) == 1 {
		c.mu.Lock()
		p, ok := c.pending[pendingKey(inv)]
		delete(c.pending, pendingKey(inv))
		c.mu.Unlock()
		if ok && time.Now().Before(p.expires) {
			c.audit(inv, "decline", "declined: "+redactTokenMaterial(p.summary), 200, true)
			return execResult{reply: "declined: `" + redactTokenMaterial(p.summary) + "` — nothing executed."}
		}
		return execResult{reply: "nothing pending to decline."}
	}
	verb, rest, ok := lookupVerb(toks)
	if !ok {
		// parser first, llm second: unknown input routes to the
		// dialogue layer only in a config thread with chat mode on,
		// behind the same gate + rate limit as any verb.
		if inv.surface == "thread" && c.chatModeOn(inv.userID) {
			if !c.cooldownExempt(ctx, inv) && !c.rateOK(inv.userID) {
				c.audit(inv, "chat", auditInput, 429, false)
				return execResult{reply: "rate limit: 20 commands/min. slow down."}
			}
			gated, err := c.gateOK(ctx, inv)
			if err != nil {
				c.audit(inv, "chat", auditInput, 502, false)
				return execResult{reply: "couldn't verify your role (discord error). nothing executed."}
			}
			if !gated {
				c.audit(inv, "chat", auditInput, 403, false)
				return execResult{reply: "not for you. config commands need a role at or above mine."}
			}
			c.mu.Lock()
			delete(c.pending, pendingKey(inv))
			c.mu.Unlock()
			reply, _ := c.runChat(ctx, inv, input)
			return execResult{reply: reply}
		}
		c.audit(inv, "unknown", auditInput, 400, false)
		msg := fmt.Sprintf("unknown verb %q.", toks[0])
		if s := suggestions(toks[0]); len(s) > 0 {
			msg += " nearest: " + strings.Join(s, ", ") + "."
		}
		return execResult{reply: msg + " `help` for the list. nothing executed."}
	}
	// oz dec 14: owner+admin exempt from ALL cooldowns/rate limits.
	exempt := c.cooldownExempt(ctx, inv)
	if !exempt && !c.rateOK(inv.userID) {
		c.audit(inv, verb.name, auditInput, 429, false)
		return execResult{reply: "rate limit: 20 commands/min. slow down."}
	}
	if left := c.verbCooldownLeft(inv, verb.name, exempt); left > 0 {
		c.audit(inv, verb.name, auditInput, 429, false)
		return execResult{reply: fmt.Sprintf("cooldown — %ds.", left)}
	}
	// np/help/commands: anyone on slash (§9.1); thread stays gated.
	if !(inv.surface == "slash" && anyoneSlash[verb.name]) {
		gated, err := c.gateOK(ctx, inv)
		if err != nil {
			c.audit(inv, verb.name, auditInput, 502, false)
			return execResult{reply: "couldn't verify your role (discord error). nothing executed."}
		}
		if !gated {
			c.audit(inv, verb.name, auditInput, 403, false)
			return execResult{reply: "not for you. config commands need a role at or above mine."}
		}
	}
	if inv.surface == "channel" && privateVerbs[verb.name] {
		c.audit(inv, verb.name+":public-refused", auditInput, 403, false)
		return execResult{reply: "`" + verb.name + "` is config-thread only. `/config` opens yours; nothing executed here."}
	}
	if (verb.destructive || dynamicConfirm(verb.name, rest)) && !confirmed {
		summary := auditInput
		c.mu.Lock()
		c.pending[pendingKey(inv)] = &pendingConfirm{
			command: input, summary: summary, expires: time.Now().Add(confirmWindow)}
		c.mu.Unlock()
		c.audit(inv, verb.name+":pending", auditInput, 200, true)
		how := "reply `confirm` within 120s to execute; anything else cancels."
		if inv.surface == "slash" {
			how = "press confirm within 120s to execute."
		}
		return execResult{
			reply:          fmt.Sprintf("pending: `%s` — %s", summary, how),
			needsConfirm:   true,
			confirmSummary: summary,
		}
	}
	// a fresh non-confirm command cancels any pending one (thread rule:
	// anything else cancels).
	if inv.surface == "thread" || inv.surface == "channel" {
		c.mu.Lock()
		delete(c.pending, pendingKey(inv))
		c.mu.Unlock()
	}
	reply, status := c.runVerb(ctx, inv, verb, rest, input)
	c.audit(inv, verb.name, auditInput, status, status < 400)
	res := execResult{reply: reply}
	// a chat turn that stashed a proposal needs the confirm affordance
	// (slash button; thread uses the confirm keyword).
	if verb.name == "chat" {
		c.mu.Lock()
		if p, ok := c.pending[pendingKey(inv)]; ok && len(p.commands) > 0 {
			res.needsConfirm = true
			res.confirmSummary = p.summary
		}
		c.mu.Unlock()
	}
	return res
}

func (c *controlCore) resolveConfirm(ctx context.Context, inv invoker) execResult {
	key := pendingKey(inv)
	c.mu.Lock()
	p, ok := c.pending[key]
	if ok {
		delete(c.pending, key)
	}
	c.mu.Unlock()
	if !ok || time.Now().After(p.expires) {
		c.audit(inv, "confirm", "confirm", 400, false)
		return execResult{reply: "nothing pending to confirm (or it expired)."}
	}
	if len(p.commands) == 0 {
		return c.execute(ctx, inv, p.command, true)
	}
	// llm proposal: each command re-enters the core unconfirmed, so
	// gate/rate/audit apply per command and a destructive verb inside
	// the proposal still pends for its own confirm (rest dropped).
	c.audit(inv, "chat-confirm", "confirmed proposal: "+strings.Join(p.commands, " ; "), 200, true)
	var replies []string
	for i, cmd := range p.commands {
		res := c.execute(ctx, inv, cmd, false)
		replies = append(replies, res.reply)
		if res.needsConfirm {
			if i < len(p.commands)-1 {
				replies = append(replies, "(remaining proposed commands dropped; confirm this one or start over.)")
			}
			return execResult{reply: strings.Join(replies, "\n"),
				needsConfirm: true, confirmSummary: res.confirmSummary}
		}
	}
	return execResult{reply: strings.Join(replies, "\n")}
}

// confirmButton is the slash-surface confirm: same pending store,
// keyed by user|slash, custom_id carries no authority by itself.
func (c *controlCore) confirmButton(ctx context.Context, inv invoker) execResult {
	inv.surface = "slash"
	return c.resolveConfirm(ctx, inv)
}

func (c *controlCore) reason(inv invoker) string {
	return fmt.Sprintf("discord control: %s via %s", inv.userID, inv.surface)
}

func (c *controlCore) resolveChannel(ctx context.Context, arg string) (guildChannel, error) {
	chans, err := c.svc.fetchChannels(ctx, c.cfg.guildID)
	if err != nil {
		return guildChannel{}, err
	}
	if strings.HasPrefix(arg, "<#") && strings.HasSuffix(arg, ">") {
		id := arg[2 : len(arg)-1]
		for _, ch := range chans {
			if ch.ID == id {
				return ch, nil
			}
		}
		return guildChannel{}, fmt.Errorf("channel %s not in this guild", arg)
	}
	name := strings.TrimPrefix(arg, "#")
	var matches []guildChannel
	for _, ch := range chans {
		if strings.EqualFold(ch.Name, name) {
			matches = append(matches, ch)
		}
	}
	if len(matches) == 0 {
		return guildChannel{}, fmt.Errorf("no channel named %q", name)
	}
	if len(matches) > 1 {
		ids := []string{}
		for _, m := range matches {
			ids = append(ids, "<#"+m.ID+">")
		}
		return guildChannel{}, fmt.Errorf("%q is ambiguous: %s — use the mention", name, strings.Join(ids, " "))
	}
	return matches[0], nil
}

func (c *controlCore) resolveRole(ctx context.Context, arg string) (guildRole, error) {
	if err := c.refreshCache(ctx); err != nil {
		return guildRole{}, err
	}
	c.cacheMu.Lock()
	roles := c.roles
	c.cacheMu.Unlock()
	if strings.HasPrefix(arg, "<@&") && strings.HasSuffix(arg, ">") {
		id := arg[3 : len(arg)-1]
		for _, r := range roles {
			if r.ID == id {
				return r, nil
			}
		}
		return guildRole{}, fmt.Errorf("role %s not in this guild", arg)
	}
	name := strings.TrimPrefix(arg, "@")
	var matches []guildRole
	for _, r := range roles {
		if strings.EqualFold(r.Name, name) {
			matches = append(matches, r)
		}
	}
	if len(matches) == 0 {
		return guildRole{}, fmt.Errorf("no role named %q", name)
	}
	if len(matches) > 1 {
		return guildRole{}, fmt.Errorf("%q is ambiguous — use the mention", name)
	}
	return matches[0], nil
}

// gitlogControl GET/POSTs the loopback control channel in casu-gitlog.
func (c *controlCore) gitlogControl(ctx context.Context, patch map[string]any) (map[string]any, error) {
	if c.cfg.controlSecret == "" {
		return nil, fmt.Errorf("control channel not configured (CONTROL_HMAC_SECRET unset)")
	}
	var body []byte
	method := http.MethodGet
	if patch != nil {
		method = http.MethodPost
		body, _ = json.Marshal(patch)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.gitlogURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, []byte(c.cfg.controlSecret))
	mac.Write(body)
	req.Header.Set("x-control-signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("content-type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlog control unreachable: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("gitlog control %d: %s", resp.StatusCode, truncateRunes(string(raw), 200))
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

func onOff(s string) (bool, bool) {
	switch strings.ToLower(s) {
	case "on":
		return true, true
	case "off":
		return false, true
	}
	return false, false
}

func (c *controlCore) runVerb(ctx context.Context, inv invoker, verb verbDef, rest []string, input string) (string, int) {
	d := c.svc.discord
	reason := c.reason(inv)
	usageErr := func() (string, int) {
		return fmt.Sprintf("usage: `%s`", verb.usage), 400
	}
	switch verb.name {
	case "help":
		if len(rest) > 0 {
			return c.runCommands(ctx, inv, rest)
		}
		return c.overflowReply(ctx, inv, "help.txt", helpText(),
			"verb list:"), 200
	case "status":
		st, err := c.gitlogControl(ctx, nil)
		feedLine := "feeds: control channel unreachable"
		if err == nil {
			feedLine = fmt.Sprintf("hail %v · blog feed %v · gitlog feed %v\nhail text: %s",
				onOffWord(st["hail_enabled"]), onOffWord(st["blog_enabled"]),
				onOffWord(st["gitlog_enabled"]), st["hail_template"])
		}
		locks := []string{}
		if chans, err := c.svc.fetchChannels(ctx, c.cfg.guildID); err == nil {
			for _, ch := range chans {
				for _, ow := range ch.Overwrites {
					if ow.ID == c.cfg.guildID && ow.Deny == lockDenyBits {
						locks = append(locks, "#"+ch.Name)
					}
				}
			}
		}
		sort.Strings(locks)
		c.mu.Lock()
		sigFails, lastPoll := c.sigFails, c.lastPoll
		c.mu.Unlock()
		return fmt.Sprintf("%s\n%s\nlocked channels: %s\nopen asks: %d · ask lane %s · dialogue layer %s (model %s, chat mode %s for you)\nuptime %s · thread poller last cycle %s · bad signatures %d",
			feedLine, c.gatewayStatusLine(), strings.Join(locks, ", "), c.openAskCount(),
			map[bool]string{true: "configured", false: "not configured"}[c.bidipoqoConfigured()],
			map[bool]string{true: "configured", false: "not configured"}[c.chatConfigured()],
			c.currentModel(),
			map[bool]string{true: "on", false: "off"}[c.chatModeOn(inv.userID)],
			time.Since(c.started).Round(time.Second), pollWord(lastPoll), sigFails), 200
	case "lock", "unlock":
		if len(rest) != 1 {
			return usageErr()
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		locked := false
		for _, ow := range ch.Overwrites {
			if ow.ID == c.cfg.guildID && ow.Deny == lockDenyBits {
				locked = true
			}
		}
		if verb.name == "lock" {
			if locked {
				return fmt.Sprintf("#%s already locked, nothing changed", ch.Name), 200
			}
			_, status, err := d.do(ctx, "PUT",
				"/channels/"+ch.ID+"/permissions/"+c.cfg.guildID,
				map[string]any{"type": 0, "allow": "0", "deny": lockDenyBits}, reason)
			if err != nil {
				return "lock failed: " + err.Error(), status
			}
			return fmt.Sprintf("locked #%s: @everyone send/threads denied (was: open)", ch.Name), 200
		}
		if !locked {
			return fmt.Sprintf("#%s has no lock overwrite, nothing changed", ch.Name), 200
		}
		_, status, err := d.do(ctx, "DELETE",
			"/channels/"+ch.ID+"/permissions/"+c.cfg.guildID, nil, reason)
		if err != nil {
			return "unlock failed: " + err.Error(), status
		}
		return fmt.Sprintf("unlocked #%s: @everyone overwrite cleared (was: locked)", ch.Name), 200
	case "hail":
		if len(rest) != 1 {
			return usageErr()
		}
		on, ok := onOff(rest[0])
		if !ok {
			return usageErr()
		}
		st, err := c.gitlogControl(ctx, map[string]any{"hail_enabled": on})
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("hail %s", onOffWord(st["hail_enabled"])), 200
	case "hail text":
		if len(rest) == 0 {
			return usageErr()
		}
		tmpl := strings.Join(rest, " ")
		if !strings.Contains(tmpl, "{user}") {
			return "hail template must contain {user}", 400
		}
		if _, err := c.gitlogControl(ctx, map[string]any{"hail_template": tmpl}); err != nil {
			return err.Error(), 502
		}
		return "hail text set: " + tmpl, 200
	case "feed":
		if len(rest) != 2 || (rest[0] != "blog" && rest[0] != "gitlog") {
			return usageErr()
		}
		on, ok := onOff(rest[1])
		if !ok {
			return usageErr()
		}
		key := rest[0] + "_enabled"
		st, err := c.gitlogControl(ctx, map[string]any{key: on})
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("%s feed %s", rest[0], onOffWord(st[key])), 200
	case "slowmode":
		if len(rest) != 2 {
			return usageErr()
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		secs, err := strconv.Atoi(rest[1])
		if err != nil || secs < 0 || secs > 21600 {
			return "seconds must be 0-21600", 400
		}
		_, status, err := d.do(ctx, "PATCH", "/channels/"+ch.ID,
			map[string]any{"rate_limit_per_user": secs}, reason)
		if err != nil {
			return "slowmode failed: " + err.Error(), status
		}
		return fmt.Sprintf("#%s slowmode %ds (was: %ds)", ch.Name, secs, ch.Slowmode), 200
	case "topic":
		if len(rest) < 2 {
			return usageErr()
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		text := strings.Join(rest[1:], " ")
		_, status, err := d.do(ctx, "PATCH", "/channels/"+ch.ID,
			map[string]any{"topic": text}, reason)
		if err != nil {
			return "topic failed: " + err.Error(), status
		}
		return fmt.Sprintf("#%s topic set (was: %q)", ch.Name, truncateRunes(ch.Topic, 80)), 200
	case "role color":
		if len(rest) != 2 {
			return usageErr()
		}
		role, err := c.resolveRole(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		hexStr := strings.TrimPrefix(rest[1], "#")
		n, err := strconv.ParseInt(hexStr, 16, 32)
		if err != nil || len(hexStr) != 6 {
			return "color must be #rrggbb", 400
		}
		_, status, err := d.do(ctx, "PATCH",
			"/guilds/"+c.cfg.guildID+"/roles/"+role.ID,
			map[string]any{"color": n}, reason)
		if err != nil {
			return "role color failed: " + err.Error(), status
		}
		return fmt.Sprintf("@%s color #%06x (was: #%06x)", role.Name, n, role.Color), 200
	case "role name":
		if len(rest) < 2 {
			return usageErr()
		}
		role, err := c.resolveRole(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		name := strings.Join(rest[1:], " ")
		for _, bad := range []string{"admin", "tacitus", "mu"} {
			if strings.EqualFold(name, bad) {
				return fmt.Sprintf("refusing rename to %q: collision with a load-bearing name", name), 400
			}
		}
		_, status, err := d.do(ctx, "PATCH",
			"/guilds/"+c.cfg.guildID+"/roles/"+role.ID,
			map[string]any{"name": name}, reason)
		if err != nil {
			return "role name failed: " + err.Error(), status
		}
		c.cacheMu.Lock()
		c.cacheAt = time.Time{}
		c.cacheMu.Unlock()
		return fmt.Sprintf("role @%s renamed to @%s", role.Name, name), 200
	case "ask tacitus":
		return c.runAsk(ctx, inv, input)
	case "chat":
		return c.runChatVerb(ctx, inv, input)
	case "model":
		return c.runModelVerb(ctx, inv, rest)
	case "token":
		return c.runTokenVerb(ctx, inv, rest)
	case "config":
		threadID, created, err := c.openConfigThread(ctx, inv)
		if err != nil {
			return "config thread failed: " + err.Error(), 502
		}
		if created {
			return fmt.Sprintf("config thread opened: <#%s>", threadID), 200
		}
		return fmt.Sprintf("config thread: <#%s>", threadID), 200
	case "close":
		if inv.surface != "thread" || inv.channelID == "" {
			return "close only works inside your config thread", 400
		}
		_, status, err := d.do(ctx, "PATCH", "/channels/"+inv.channelID,
			map[string]any{"archived": true}, reason)
		if err != nil {
			return "close failed: " + err.Error(), status
		}
		return "archived. `/config` reopens with history intact.", 200
	case "commands":
		return c.runCommands(ctx, inv, rest)
	case "plug":
		return c.runPlug(ctx, inv, rest)
	case "throttle":
		return c.runThrottle(ctx, inv, rest)
	case "remind":
		return c.runRemind(ctx, inv, rest, input)
	case "say":
		return c.runSay(ctx, inv, rest)
	case "url":
		return c.runURL(ctx, inv, rest)
	case "excuse", "success":
		return c.runFlavorVerb(ctx, inv, verb.name, rest)
	case "mu":
		return c.runMu(ctx, inv, rest)
	case "acl":
		return c.runACL(ctx, inv, rest)
	case "poll":
		return c.runPoll(ctx, inv, rest)
	case "art":
		return c.runArt(ctx, inv, rest)
	case "votes":
		return c.runVotes(ctx, inv, rest)
	case "cooldown":
		return c.runCooldown(ctx, inv, rest)
	case "np":
		link := len(rest) > 0 && strings.ToLower(rest[0]) == "link"
		return c.npLine(ctx, link), 200 // "" = silence, faithful §5
	}
	return "unimplemented verb " + verb.name, 500
}

func onOffWord(v any) string {
	if b, ok := v.(bool); ok && b {
		return "on"
	}
	return "off"
}

func pollWord(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return time.Since(t).Round(time.Second).String() + " ago"
}
