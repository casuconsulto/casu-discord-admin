package main

// tcpbot mirror phase 5 (TCP-MIRROR-SPEC.md §7/§9): tacitus operator
// verbs in the same command-table shape as mu's — one declaration
// drives /tacitus slash (named params, choices, channel/role/user
// types) + config-thread keyword (incl. :colon and dot forms).
// discord caps a slash command at 25 subcommands, so operator verbs
// nest under /tacitus ops <verb>; np/help/commands stay top-level
// (anyone, slash). rest-only: no gateway, ears stay mu's (§9.2).
// mu state is reached over the loopback hmac seam (§7.1); mu asleep
// degrades to a fallback excuse, never invented numbers.
// oz ruling dec 14: server owner + admin exempt from ALL cooldowns
// and rate limits on tacitus verbs too.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// mirror verbs appended to verbTable at init so help/suggestions/
// slash generation all see one table.
var mirrorVerbs = []verbDef{
	{"commands", "commands [x]", "discover verbs (both bots, fuzzy)", false, "commands",
		[]slashOpt{{"query", "verb or keyword to find", 3, false, nil}}},
	{"np", "np [link]  (:np / :np.link)", "now playing, silent when idle", false, "np",
		[]slashOpt{{"link", "append listen link", 5, false, nil}}},
	{"plug", "plug [list|commands [x]]", "both bots' modules + state", false, "plug",
		[]slashOpt{{"query", "list, commands, or a module", 3, false, nil}}},
	{"throttle", "throttle [target] | throttle set <target> <param> <val> | throttle toggle|reset <target>",
		"per-verb/family throttle config (mu enforces)", false, "throttle",
		[]slashOpt{{"action", "summary/set/toggle/reset", 3, false,
			[]string{"summary", "set", "toggle", "reset"}},
			{"target", "verb or family (markov, art, triggers, ai…)", 3, false, nil},
			{"param", "enabled/cooldown_s/group_size/line_delay/group_delay", 3, false,
				[]string{"enabled", "cooldown_s", "group_size", "line_delay", "group_delay"}},
			{"value", "new value", 3, false, nil}}},
	{"remind", "remind [in 2h|tomorrow] <text> | remind list | remind rm /<regex>/[g]",
		"self reminders, dm delivery when due", false, "remind",
		[]slashOpt{{"action", "add/list/rm", 3, false, []string{"add", "list", "rm"}},
			{"text", "reminder text, or /regex/ for rm", 3, false, nil}}},
	{"say", "say <text> | say #channel <text>", "speak as tacitus (confirm cross-channel)", false, "say",
		// text not slash-required: discord demands required options
		// first, channel must precede text for keyword reconstruction;
		// handler validates non-empty.
		[]slashOpt{{"channel", "target channel (omit = here)", 7, false, nil},
			{"text", "what to say", 3, false, nil}}},
	{"url", "url rand|find <q>|list [q|all]|info <url>", "recorded urls via mu seam; info = title lookup", false, "url",
		[]slashOpt{{"mode", "rand/find/list/info", 3, false,
			[]string{"rand", "find", "list", "info"}},
			{"query", "search text or url", 3, false, nil}}},
	{"excuse", "excuse | excuse add <text>", "draw/add an excuse (shared db)", false, "excuse",
		[]slashOpt{{"action", "draw/add", 3, false, []string{"draw", "add"}},
			{"text", "phrase to add (vars: {nick} {someone} {channel}…)", 3, false, nil}}},
	{"success", "success | success add <text>", "draw/add a success phrase (shared db)", false, "success",
		[]slashOpt{{"action", "draw/add", 3, false, []string{"draw", "add"}},
			{"text", "phrase to add", 3, false, nil}}},
	{"mu", "mu status | mu ai #channel on|off | mu ai-absurd #channel <0-3> | mu ai-kill | mu purge <user> [what] | mu purge-seed",
		"mu status, ai-room config, purge (confirm kill/purge)", false, "mu",
		[]slashOpt{{"action", "status/ai/ai-absurd/ai-kill/purge/purge-seed", 3, false,
			[]string{"status", "ai", "ai-absurd", "ai-kill", "purge", "purge-seed"}},
			{"channel", "room for ai config", 7, false, nil},
			{"state", "on/off", 3, false, []string{"on", "off"}},
			{"absurdity", "0-3", 4, false, nil},
			{"user", "purge target", 6, false, nil},
			{"what", "urls/karma/optout/all", 3, false,
				[]string{"urls", "karma", "optout", "all"}}}},
	{"acl", "acl [get <user>]", "who passes the role gate and why (read-only view)", false, "acl",
		[]slashOpt{{"user", "user to inspect", 6, false, nil}}},
	{"poll", "poll \"question\" opt1 opt2… | poll #channel \"q\" a b | poll results #channel <msgid>",
		"native discord poll + vote tally readback", false, "poll",
		[]slashOpt{{"action", "create/results", 3, false, []string{"create", "results"}},
			{"channel", "channel (omit = here)", 7, false, nil},
			{"question", "poll question", 3, false, nil},
			{"options", "comma-separated options (2-10)", 3, false, nil},
			{"message_id", "poll message id (results)", 3, false, nil}}},
	{"art", "art hide <name> | art unhide <name>", "exclude a piece from mu random/search", false, "art",
		[]slashOpt{{"action", "hide/unhide", 3, true, []string{"hide", "unhide"}},
			{"name", "piece name", 3, true, nil}}},
	{"votes", "votes <user>", "karma tally readback (mu votes, tacitus reads)", false, "votes",
		[]slashOpt{{"user", "whose tally", 6, true, nil}}},
	{"cooldown", "cooldown list | cooldown set <@user|username|#channel> <seconds> [verb] | cooldown revoke <@user|username> [verb] | cooldown reset <@user|username|#channel> [verb]",
		"mu cooldown overrides per user/channel/verb (0 = revoked; oz dec 19)", false, "cooldown",
		[]slashOpt{{"action", "list/set/revoke/reset", 3, false,
			[]string{"list", "set", "revoke", "reset"}},
			{"user", "target user", 6, false, nil},
			{"seconds", "cooldown seconds (0 = none)", 4, false, nil},
			{"verb", "mu verb (omit = all verbs)", 3, false, nil},
			{"channel", "target channel instead of user", 7, false, nil}}},
}

// verbs nested under /tacitus ops (25-subcommand cap).
var opsGroup = map[string]bool{
	"plug": true, "throttle": true, "remind": true, "say": true,
	"url": true, "excuse": true, "success": true, "mu": true,
	"acl": true, "poll": true, "art": true, "votes": true,
	"cooldown": true,
}

// anyone may run these on slash (§9.1 np; help/commands discovery).
var anyoneSlash = map[string]bool{"np": true, "help": true, "commands": true}

// per-verb cooldown seconds (tacitus side); owner/admin exempt.
var verbCooldown = map[string]int{
	"np": 5, "url": 5, "excuse": 5, "success": 5, "plug": 10,
	"commands": 5, "help": 5, "poll": 30, "say": 5, "votes": 5,
}

func init() { verbTable = append(verbTable, mirrorVerbs...) }

// normalizeMirrorInput: :colon and dot forms -> keyword form.
// :np.link -> "np link", :excuse.add x -> "excuse add x",
// :plug.commands -> "plug commands", :commands -> "commands".
func normalizeMirrorInput(input string) string {
	s := strings.TrimSpace(input)
	if strings.HasPrefix(s, ":") && !strings.Contains(s, " ") &&
		strings.HasSuffix(s, ":") && len(s) > 1 {
		return s // :emoji: shape, not a verb; lookup will refuse
	}
	s = strings.TrimPrefix(s, ":")
	toks := tokenize(s)
	if len(toks) == 0 {
		return s
	}
	first := strings.ToLower(toks[0])
	if strings.Contains(first, ".") {
		parts := strings.Split(first, ".")
		// only expand when the head is a known verb
		for _, v := range verbTable {
			if v.name == parts[0] {
				toks = append(parts, toks[1:]...)
				break
			}
		}
	}
	// rejoin preserving quoted segments via tokenize round-trip:
	// quote tokens containing spaces.
	for i, t := range toks {
		if strings.Contains(t, " ") {
			toks[i] = strconv.Quote(t)
		}
	}
	return strings.Join(toks, " ")
}

// dynamicConfirm: say cross-channel, mu kill/purge (§9.4/§9.6).
func dynamicConfirm(verb string, rest []string) bool {
	switch verb {
	case "say":
		return len(rest) > 1 && (strings.HasPrefix(rest[0], "#") ||
			strings.HasPrefix(rest[0], "<#"))
	case "mu":
		if len(rest) == 0 {
			return false
		}
		switch strings.ToLower(rest[0]) {
		case "ai-kill", "purge", "purge-seed":
			return true
		}
	}
	return false
}

// cooldownExempt: owner or admin role (oz dec 14, all limits).
func (c *controlCore) cooldownExempt(ctx context.Context, inv invoker) bool {
	if err := c.refreshCache(ctx); err != nil {
		return false
	}
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	if inv.userID == c.ownerID {
		return true
	}
	byID := map[string]string{}
	for _, r := range c.roles {
		byID[r.ID] = r.Name
	}
	for _, id := range inv.roleIDs {
		if strings.EqualFold(byID[id], "admin") {
			return true
		}
	}
	return false
}

// verbCooldownLeft records use; 0 = allowed. exempt never recorded,
// so exempt use never starts a cooldown blocking others.
func (c *controlCore) verbCooldownLeft(inv invoker, verb string, exempt bool) int {
	secs, ok := verbCooldown[verb]
	if !ok || exempt {
		return 0
	}
	key := "verb:" + verb + ":" + inv.userID
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.verbCool == nil {
		c.verbCool = map[string]time.Time{}
	}
	if last, seen := c.verbCool[key]; seen {
		if left := secs - int(time.Since(last).Seconds()); left > 0 {
			return left
		}
	}
	c.verbCool[key] = time.Now()
	return 0
}

// --- mu seam client (§7.1) ---------------------------------------------------

var fallbackExcuses = []string{
	"mu is asleep and took the excuse db with it",
	"the clown store is unreachable, blame the void",
	"someone unplugged the 無",
}

func (c *controlCore) seamCall(ctx context.Context, method, path string,
	payload any) (map[string]any, error) {
	if c.cfg.clownSeamSecret == "" {
		return nil, fmt.Errorf("mu seam not configured (CLOWN_SEAM_SECRET unset)")
	}
	var body []byte
	if payload != nil {
		body, _ = json.Marshal(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method,
		c.cfg.clownSeamURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonceBytes := make([]byte, 8)
	_, _ = rand.Read(nonceBytes)
	nonce := hex.EncodeToString(nonceBytes)
	signer := newSigner(c.cfg.clownSeamSecret)
	req.Header.Set("x-casu-timestamp", ts)
	req.Header.Set("x-casu-nonce", nonce)
	req.Header.Set("x-casu-signature",
		signer.sign(ts, nonce, method, strings.Split(path, "?")[0], body))
	req.Header.Set("content-type", "application/json")
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("mu is asleep (seam unreachable)")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("mu seam bad reply (%d)", resp.StatusCode)
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("mu seam %d: %v", resp.StatusCode, out["error"])
	}
	return out, nil
}

func (c *controlCore) flavor(ctx context.Context, kind string, inv invoker, cmd string) string {
	out, err := c.seamCall(ctx, "POST", "/clown/flavor", map[string]any{
		"kind": kind,
		"ctx":  map[string]any{"nick": inv.username, "cmd": cmd},
	})
	if err != nil || out["phrase"] == nil {
		if kind == "success" {
			return "mu is asleep, but presumably it went fine"
		}
		return fallbackExcuses[time.Now().Unix()%int64(len(fallbackExcuses))]
	}
	return fmt.Sprint(out["phrase"])
}

// --- paste overflow: long output as .txt attachment (§9.1) -------------------

func (c *controlCore) postAttachment(ctx context.Context, channelID,
	filename, content string) error {
	if channelID == "" {
		return fmt.Errorf("no channel for attachment")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	payload, _ := json.Marshal(map[string]any{
		"attachments": []map[string]any{{"id": 0, "filename": filename}},
	})
	_ = mw.WriteField("payload_json", string(payload))
	part, err := mw.CreateFormFile("files[0]", filename)
	if err != nil {
		return err
	}
	_, _ = part.Write([]byte(content))
	_ = mw.Close()
	req, err := http.NewRequestWithContext(ctx, "POST",
		c.svc.discord.base+"/channels/"+channelID+"/messages", &buf)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", "Bot "+c.svc.discord.token)
	req.Header.Set("content-type", mw.FormDataContentType())
	resp, err := c.svc.discord.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("discord %d: %s", resp.StatusCode, raw)
	}
	return nil
}

// overflowReply: inline if it fits, else attachment + short line.
func (c *controlCore) overflowReply(ctx context.Context, inv invoker,
	filename, full, summary string) string {
	if len([]rune(full)) <= 1900 {
		return full
	}
	if err := c.postAttachment(ctx, inv.channelID, filename, full); err != nil {
		return summary + "\n(attachment failed: " + err.Error() + ")\n" +
			truncateRunes(full, 1500)
	}
	return summary + " (full output attached as " + filename + ")"
}

// --- help / commands discovery ----------------------------------------------

func helpText() string {
	var b strings.Builder
	b.WriteString("tacitus verbs (keyword in any channel — bare or `@tacitus <verb>`, `@tacitus` optional — config thread, `/tacitus …` slash, `:verb` colon forms work too; chat/ask/model/token stay config-thread only):\n")
	for _, v := range verbTable {
		where := ""
		if opsGroup[v.name] {
			where = " [/tacitus ops " + v.slashName + "]"
		} else if v.slashName != "" && v.name != "token" {
			where = " [/tacitus " + v.slashName + "]"
		}
		fmt.Fprintf(&b, "`%s` — %s%s\n", v.usage, v.desc, where)
	}
	b.WriteString("mu clown verbs live on mu: `:help` / `/mu help` in public rooms " +
		"(markov, arith, art, toilet, excuse, karma…).\n")
	b.WriteString("destructive verbs ask for `confirm`. everything is audit-logged. " +
		"owner+admin exempt from cooldowns.")
	return b.String()
}

func (c *controlCore) runCommands(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) == 0 {
		return c.overflowReply(ctx, inv, "commands.txt", helpText(),
			"verb list:"), 200
	}
	q := strings.ToLower(strings.Join(rest, " "))
	if v, _, ok := lookupVerb(tokenize(normalizeMirrorInput(q))); ok {
		return fmt.Sprintf("`%s` — %s", v.usage, v.desc), 200
	}
	var hits []string
	for _, v := range verbTable {
		if strings.Contains(v.name, q) || strings.Contains(
			strings.ToLower(v.desc), q) || strings.Contains(v.usage, q) {
			hits = append(hits, fmt.Sprintf("`%s` — %s", v.usage, v.desc))
		}
	}
	if len(hits) == 0 {
		msg := fmt.Sprintf("no verb matching %q.", q)
		if s := suggestions(q); len(s) > 0 {
			msg += " nearest: " + strings.Join(s, ", ") + "."
		}
		return msg + " `commands` for the list.", 200
	}
	return strings.Join(hits, "\n"), 200
}

// --- plug ---------------------------------------------------------------------

func (c *controlCore) runPlug(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) > 0 && strings.ToLower(rest[0]) == "commands" {
		return c.runCommands(ctx, inv, rest[1:])
	}
	var b strings.Builder
	b.WriteString("tacitus modules: control(slash+thread) ask chat model-picker " +
		"mirror(plug/throttle/remind/say/url/excuse/success/mu/acl/poll/art/votes/np) " +
		"event-seam reminders — rest-only, no gateway\n")
	out, err := c.seamCall(ctx, "GET", "/clown/healthz", nil)
	if err != nil {
		b.WriteString("mu: asleep (" + err.Error() + ") — " +
			c.flavor(ctx, "excuse", inv, "plug"))
		return b.String(), 200
	}
	counts, _ := out["counts"].(map[string]any)
	ai, _ := out["ai"].(map[string]any)
	rooms, _ := ai["rooms"].([]any)
	awake := []string{}
	for _, r := range rooms {
		if rm, ok := r.(map[string]any); ok && rm["enabled"] == true {
			awake = append(awake, fmt.Sprintf("<#%v>(absurdity %v)",
				rm["channel_id"], rm["absurdity"]))
		}
	}
	fmt.Fprintf(&b, "mu modules: clown(markov/arith/art/toilet/triggers/karma/url-record) "+
		"ai-participant seam — intent_ok=%v guild_gate=%v uptime=%vs\n",
		out["intent_ok"], out["guild_gate"], out["uptime_s"])
	fmt.Fprintf(&b, "mu store: urls=%v karma_votes=%v opt_outs=%v art_captures=%v "+
		"art_hidden=%v flavor=%v\n", counts["urls"], counts["karma_votes"],
		counts["opt_outs"], counts["art_captures"], counts["art_hidden"],
		counts["flavor"])
	if ai["killed"] == true {
		b.WriteString("mu ai: KILLED (latch on; re-enable room by room)\n")
	} else if len(awake) > 0 {
		b.WriteString("mu ai awake: " + strings.Join(awake, ", ") + "\n")
	} else {
		b.WriteString("mu ai: no rooms awake\n")
	}
	if th, ok := out["throttle"].(map[string]any); ok && len(th) > 0 {
		b.WriteString("throttle overrides: " + fmt.Sprint(th))
	} else {
		b.WriteString("throttle: spec defaults")
	}
	return b.String(), 200
}

// --- throttle -----------------------------------------------------------------

var throttleTargets = map[string]bool{
	"default": true, "art": true, "toilet": true, "cowsay": true,
	"fortune": true, "markov": true, "chainsaw": true, "triggers": true,
	"ai": true, "excuse": true, "success": true, "barf": true,
	"helo": true, "score": true, "url": true, "help": true,
	"status": true, "arith": true, "karma": true, "regice": true,
}

func (c *controlCore) runThrottle(ctx context.Context, inv invoker, rest []string) (string, int) {
	summary := func() (string, int) {
		out, err := c.seamCall(ctx, "GET", "/clown/throttle", nil)
		if err != nil {
			return err.Error() + ". " + c.flavor(ctx, "excuse", inv, "throttle"), 502
		}
		th, _ := out["throttle"].(map[string]any)
		if len(th) == 0 {
			return "throttle: spec defaults everywhere. " +
				"`throttle set <target> cooldown_s <s>` / `throttle toggle <target>`; " +
				"targets: families + any mu verb. owner+admin exempt regardless.", 200
		}
		keys := make([]string, 0, len(th))
		for k := range th {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("throttle overrides (mu enforces, cached ≤60s):\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "%s: %v\n", k, th[k])
		}
		return strings.TrimSpace(b.String()), 200
	}
	if len(rest) == 0 || strings.ToLower(rest[0]) == "summary" {
		return summary()
	}
	action := strings.ToLower(rest[0])
	switch action {
	case "set":
		if len(rest) != 4 {
			return "usage: `throttle set <target> <param> <val>`", 400
		}
		target, param, val := strings.ToLower(rest[1]),
			strings.ToLower(rest[2]), rest[3]
		if !throttleTargets[target] && !strings.Contains(target, ".") {
			return fmt.Sprintf("unknown throttle target %q (family or mu verb)", target), 400
		}
		if _, err := c.seamCall(ctx, "POST", "/clown/throttle",
			map[string]any{"target": target, "param": param, "value": val}); err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("throttle %s %s=%s (mu picks it up ≤60s; "+
			"cooldown_s never loosens below half spec; owner+admin exempt)",
			target, param, val), 200
	case "toggle":
		if len(rest) != 2 {
			return "usage: `throttle toggle <target>`", 400
		}
		target := strings.ToLower(rest[1])
		out, err := c.seamCall(ctx, "GET", "/clown/throttle", nil)
		if err != nil {
			return err.Error(), 502
		}
		th, _ := out["throttle"].(map[string]any)
		cur, _ := th[target].(map[string]any)
		enabled := "0"
		if cur["enabled"] == "0" {
			enabled = "1"
		}
		if _, err := c.seamCall(ctx, "POST", "/clown/throttle",
			map[string]any{"target": target, "param": "enabled",
				"value": enabled}); err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("throttle %s enabled=%s", target, enabled), 200
	case "reset":
		if len(rest) != 2 {
			return "usage: `throttle reset <target>`", 400
		}
		out, err := c.seamCall(ctx, "POST", "/clown/throttle/reset",
			map[string]any{"target": strings.ToLower(rest[1])})
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("throttle %s reset to spec defaults (%v rows cleared)",
			rest[1], out["removed"]), 200
	default:
		// throttle <target> = read one
		out, err := c.seamCall(ctx, "GET", "/clown/throttle", nil)
		if err != nil {
			return err.Error(), 502
		}
		th, _ := out["throttle"].(map[string]any)
		if v, ok := th[action]; ok {
			return fmt.Sprintf("throttle %s: %v", action, v), 200
		}
		return fmt.Sprintf("throttle %s: spec defaults (no overrides)", action), 200
	}
}

// --- cooldown overrides (oz dec 19 2026) --------------------------------------
// mu enforces, tacitus writes via seam. precedence user-verb > user >
// channel-verb > channel > default; 0 = revoked. backstop in mu:
// 600 commands/hour + 3 concurrent heavy, pathological only.
func (c *controlCore) runCooldown(ctx context.Context, inv invoker, rest []string) (string, int) {
	list := func() (string, int) {
		out, err := c.seamCall(ctx, "GET", "/clown/cooldown", nil)
		if err != nil {
			return err.Error(), 502
		}
		rows, _ := out["overrides"].([]any)
		if len(rows) == 0 {
			return "cooldown: no overrides — spec defaults everywhere. " +
				"`cooldown revoke <@user>` = no cooldown; " +
				"`cooldown set <@user> <seconds> [verb]` custom. " +
				"backstop: 600 mu commands/hour + 3 concurrent heavy jobs.", 200
		}
		var b strings.Builder
		b.WriteString("cooldown overrides (mu enforces immediately):\n")
		for _, r := range rows {
			m, _ := r.(map[string]any)
			verb, _ := m["verb"].(string)
			if verb == "" {
				verb = "all verbs"
			}
			scope, _ := m["scope"].(string)
			subject, _ := m["subject"].(string)
			fmt.Fprintf(&b, "%s %s: %vs\n",
				c.subjectLabel(ctx, scope, subject), verb, m["seconds"])
		}
		b.WriteString("backstop: 600 mu commands/hour + 3 concurrent heavy jobs (non-admin).")
		return b.String(), 200
	}
	if len(rest) == 0 || strings.ToLower(rest[0]) == "list" {
		return list()
	}
	action := strings.ToLower(rest[0])
	if action != "set" && action != "revoke" && action != "reset" {
		return "usage: `cooldown list|set <@user>|<#channel> <seconds> [verb]|revoke <@user> [verb]|reset <@user>|<#channel> [verb]`", 400
	}
	// flexible token parse: keyword and slash reconstruction differ
	// in order. subject = <@id>/<#id> mention, or bare username /
	// global name / nick / #channel-name (oz dec 19); number =
	// seconds; remaining word = verb.
	scope, subject, verb := "", "", ""
	seconds := -1
	var words []string
	for _, tok := range rest[1:] {
		switch {
		case strings.HasPrefix(tok, "<@") && strings.HasSuffix(tok, ">"):
			scope = "user"
			subject = strings.Trim(tok, "<@!>")
		case strings.HasPrefix(tok, "<#") && strings.HasSuffix(tok, ">"):
			scope = "channel"
			subject = strings.Trim(tok, "<#>")
		default:
			if n, err := strconv.Atoi(tok); err == nil {
				seconds = n
			} else {
				words = append(words, tok)
			}
		}
	}
	if subject == "" && len(words) > 0 {
		members, err := c.fetchMembers(ctx)
		if err != nil {
			return "cooldown: member lookup failed: " + err.Error(), 502
		}
		chans, _ := c.svc.fetchChannels(ctx, c.cfg.guildID)
		restWords := words[:0]
		for _, w := range words {
			if subject != "" {
				restWords = append(restWords, w)
				continue
			}
			sc, id, errStr := resolveFromLists(members, chans, w)
			if errStr != "" && strings.Contains(errStr, "ambiguous") {
				return errStr, 400
			}
			if id == "" {
				restWords = append(restWords, w)
				continue
			}
			scope, subject = sc, id
		}
		words = restWords
		if subject == "" {
			return fmt.Sprintf("cooldown: no user or channel named %q "+
				"(try <@user>, username, or #channel)", words[0]), 400
		}
	}
	if len(words) > 1 {
		return "cooldown: one verb max, got " + strings.Join(words, " "), 400
	}
	if len(words) == 1 {
		verb = strings.ToLower(words[0])
	}
	if subject == "" {
		return "cooldown: mention a user (<@…>), username, or #channel", 400
	}
	if action == "revoke" {
		seconds = 0
	}
	if action == "reset" {
		payload := map[string]any{"scope": scope, "subject": subject}
		if verb != "" {
			payload["verb"] = verb
		}
		out, err := c.seamCall(ctx, "POST", "/clown/cooldown/reset", payload)
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("cooldown %s %s reset to defaults (%v rows cleared)",
			c.subjectLabel(ctx, scope, subject), verb, out["removed"]), 200
	}
	if seconds < 0 || seconds > 86400 {
		return "cooldown seconds must be 0-86400 (0 = revoked)", 400
	}
	if _, err := c.seamCall(ctx, "POST", "/clown/cooldown",
		map[string]any{"scope": scope, "subject": subject, "verb": verb,
			"seconds": seconds, "by": inv.userID}); err != nil {
		return err.Error(), 502
	}
	verbWord := verb
	if verbWord == "" {
		verbWord = "all verbs"
	}
	return fmt.Sprintf("cooldown %s %s = %ds (mu enforces immediately; backstop 600/hr + 3 concurrent heavy still applies)",
		c.subjectLabel(ctx, scope, subject), verbWord, seconds), 200
}

// --- reminders (§9.3) -----------------------------------------------------------

type reminder struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	DueAt     time.Time `json:"due_at,omitempty"`
	Delivered bool      `json:"delivered,omitempty"`
}

func (c *controlCore) reminderPath() string {
	if c.cfg.reminderPath != "" {
		return c.cfg.reminderPath
	}
	return filepath.Join(filepath.Dir(c.cfg.statePath), "reminders.json")
}

func (c *controlCore) loadReminders() []reminder {
	b, err := os.ReadFile(c.reminderPath())
	if err != nil {
		return nil
	}
	var out []reminder
	_ = json.Unmarshal(b, &out)
	return out
}

func (c *controlCore) saveReminders(rs []reminder) {
	path := c.reminderPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, _ := json.MarshalIndent(rs, "", "  ")
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// parseDue: conservative due prefix; unparseable = no due, text as-is.
func parseDue(text string, now time.Time) (time.Time, string) {
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "tomorrow ") {
		d := now.Add(24 * time.Hour)
		return d, strings.TrimSpace(text[len("tomorrow "):])
	}
	if strings.HasPrefix(lower, "in ") {
		fields := strings.Fields(text)
		if len(fields) >= 3 {
			if d, err := time.ParseDuration(fields[1]); err == nil &&
				d > 0 && d <= 30*24*time.Hour {
				rest := strings.TrimSpace(strings.Join(fields[2:], " "))
				if rest != "" {
					return now.Add(d), rest
				}
			}
		}
	}
	return time.Time{}, text
}

func (c *controlCore) runRemind(ctx context.Context, inv invoker, rest []string, input string) (string, int) {
	// text after the verb, verbatim-ish (tokenize already ate quotes)
	text := strings.TrimSpace(strings.Join(rest, " "))
	c.mu.Lock()
	defer c.mu.Unlock()
	rs := c.loadReminders()
	switch {
	case text == "" || text == "list":
		var mine []string
		for _, r := range rs {
			if r.UserID == inv.userID && !r.Delivered {
				line := "- " + r.Text
				if !r.DueAt.IsZero() {
					line += " (due " + r.DueAt.Format("jan 2 15:04") + ")"
				}
				mine = append(mine, line)
			}
		}
		if len(mine) == 0 {
			return "no reminders. `remind <text>` / `remind in 2h <text>`", 200
		}
		return "your reminders:\n" + strings.Join(mine, "\n"), 200
	case strings.HasPrefix(text, "rm "):
		pat := strings.TrimSpace(text[3:])
		global := strings.HasSuffix(pat, "/g")
		pat = strings.TrimSuffix(pat, "/g")
		pat = strings.Trim(pat, "/")
		re, err := regexp.Compile("(?i)" + pat)
		if err != nil {
			return "bad regex: " + err.Error(), 400
		}
		kept := rs[:0]
		removed := 0
		for _, r := range rs {
			if r.UserID == inv.userID && re.MatchString(r.Text) &&
				(global || removed == 0) {
				removed++
				continue
			}
			kept = append(kept, r)
		}
		c.saveReminders(kept)
		if removed == 0 {
			return c.flavor(ctx, "excuse", inv, "remind") +
				" (nothing matched)", 200
		}
		return fmt.Sprintf("removed %d reminder(s). %s", removed,
			c.flavor(ctx, "success", inv, "remind")), 200
	default:
		addText := strings.TrimPrefix(text, "add ")
		due, body := parseDue(addText, time.Now())
		idBytes := make([]byte, 4)
		_, _ = rand.Read(idBytes)
		rs = append(rs, reminder{
			ID: hex.EncodeToString(idBytes), UserID: inv.userID,
			Text: body, CreatedAt: time.Now(), DueAt: due,
		})
		c.saveReminders(rs)
		msg := "noted: " + body + ". " + c.flavor(ctx, "success", inv, "remind")
		if !due.IsZero() {
			msg += " (dm due " + due.Format("jan 2 15:04") + ")"
		}
		return msg, 200
	}
}

// reminderPollLoop dms due reminders (rest dm) and marks delivered.
func (c *controlCore) reminderPollLoop() {
	for {
		time.Sleep(60 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		c.deliverDueReminders(ctx)
		cancel()
	}
}

func (c *controlCore) deliverDueReminders(ctx context.Context) int {
	c.mu.Lock()
	rs := c.loadReminders()
	now := time.Now()
	var due []reminder
	for i, r := range rs {
		if !r.DueAt.IsZero() && !r.Delivered && now.After(r.DueAt) {
			rs[i].Delivered = true
			due = append(due, r)
		}
	}
	if len(due) > 0 {
		c.saveReminders(rs)
	}
	c.mu.Unlock()
	for _, r := range due {
		raw, _, err := c.svc.discord.do(ctx, "POST", "/users/@me/channels",
			map[string]any{"recipient_id": r.UserID}, "")
		if err != nil {
			continue
		}
		var ch struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &ch) == nil && ch.ID != "" {
			_, _, _ = c.svc.discord.do(ctx, "POST",
				"/channels/"+ch.ID+"/messages",
				map[string]any{"content": "reminder: " + r.Text}, "")
		}
	}
	return len(due)
}

// --- say (§9.4) -----------------------------------------------------------------

func (c *controlCore) runSay(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) == 0 {
		return "usage: `say <text>` | `say #channel <text>`", 400
	}
	targetID, targetName := inv.channelID, "here"
	args := rest
	if strings.HasPrefix(rest[0], "#") || strings.HasPrefix(rest[0], "<#") {
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		// gated guild + public-or-backroom only: text channels in
		// this guild; never dm, never the other server (resolve is
		// guild-scoped already).
		if ch.Type != 0 && ch.Type != 5 {
			return "say target must be a text channel in this guild", 400
		}
		targetID, targetName, args = ch.ID, "#"+ch.Name, rest[1:]
	}
	text := strings.Join(args, " ")
	if text == "" {
		return "say what?", 400
	}
	if _, status, err := c.svc.discord.do(ctx, "POST",
		"/channels/"+targetID+"/messages",
		map[string]any{"content": truncateRunes(text, 2000),
			"allowed_mentions": map[string]any{"parse": []string{}}},
		c.reason(inv)); err != nil {
		return "say failed: " + err.Error(), status
	}
	return "said in " + targetName + ".", 200
}

// --- url (§7.3) -------------------------------------------------------------------

func formatURLRows(rows []any) string {
	var lines []string
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok {
			lines = append(lines, fmt.Sprintf("%v (seen in <#%v>, ×%v)",
				m["url"], m["channel_id"], m["seen_count"]))
		}
	}
	return strings.Join(lines, "\n")
}

func (c *controlCore) runURL(ctx context.Context, inv invoker, rest []string) (string, int) {
	mode := "rand"
	if len(rest) > 0 {
		mode = strings.ToLower(rest[0])
		rest = rest[1:]
	}
	query := strings.Join(rest, " ")
	switch mode {
	case "info":
		if query == "" {
			return "usage: `url info <url>`", 400
		}
		title, err := fetchTitle(ctx, query)
		if err != nil {
			return "title lookup failed: " + err.Error() + ". " +
				c.flavor(ctx, "excuse", inv, "url"), 200
		}
		return "Title: " + title + " (via " + query + ")", 200
	case "rand", "find", "list":
		limit := 5
		if mode == "list" && query == "all" {
			limit, query = 100, ""
		}
		path := fmt.Sprintf("/clown/url?mode=%s&q=%s&limit=%d",
			mode, url.QueryEscape(query), limit)
		out, err := c.seamCall(ctx, "GET", path, nil)
		if err != nil {
			return err.Error() + ". " + c.flavor(ctx, "excuse", inv, "url"), 502
		}
		rows, _ := out["rows"].([]any)
		total := out["total"]
		if len(rows) == 0 {
			return c.flavor(ctx, "excuse", inv, "url") +
				" (no urls recorded yet / no match)", 200
		}
		body := formatURLRows(rows)
		if limit == 100 {
			return c.overflowReply(ctx, inv, "urls.txt", body,
				fmt.Sprintf("%v recorded urls:", total)), 200
		}
		if fmt.Sprint(total) != fmt.Sprint(len(rows)) {
			body += fmt.Sprintf("\n…%v total; `url list all` for the file", total)
		}
		return body, 200
	default:
		return "usage: `url rand|find <q>|list [q|all]|info <url>`", 400
	}
}

// fetchTitle: ssrf-guarded on-demand title (§7.3).
func fetchTitle(ctx context.Context, rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("http/https only")
	}
	if err := ssrfGuard(u.Hostname()); err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("redirect cap")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to non-http")
			}
			return ssrfGuard(req.URL.Hostname())
		},
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("user-agent", "casu-discord-admin url-info")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	m := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`).
		FindSubmatch(body)
	if m == nil {
		return "", fmt.Errorf("no <title> found")
	}
	title := strings.Join(strings.Fields(string(m[1])), " ")
	return truncateRunes(title, 300), nil
}

func ssrfGuard(host string) error {
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("dns: %v", err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("refusing private/loopback target %s", host)
		}
	}
	return nil
}

// --- excuse / success manual -------------------------------------------------------

func (c *controlCore) runFlavorVerb(ctx context.Context, inv invoker,
	kind string, rest []string) (string, int) {
	if len(rest) > 0 && strings.ToLower(rest[0]) == "add" {
		text := strings.Join(rest[1:], " ")
		if text == "" {
			return "usage: `" + kind + " add <text>`", 400
		}
		if strings.Contains(text, "@everyone") || strings.Contains(text, "@here") {
			return "no mass mentions in flavor text", 400
		}
		out, err := c.seamCall(ctx, "POST", "/clown/flavor/add",
			map[string]any{"kind": kind, "text": text, "by": inv.userID})
		if err != nil {
			return err.Error() + ". " + c.flavor(ctx, "excuse", inv, kind), 502
		}
		if out["inserted"] == true {
			return c.flavor(ctx, "success", inv, kind) + " (added)", 200
		}
		return c.flavor(ctx, "excuse", inv, kind) + " (already in the db)", 200
	}
	name := inv.username
	if name == "" {
		name = inv.userID
	}
	return name + ": " + c.flavor(ctx, kind, inv, kind), 200
}

// --- mu config verb (§10.1/§9.6) -----------------------------------------------------

func (c *controlCore) runMu(ctx context.Context, inv invoker, rest []string) (string, int) {
	action := "status"
	if len(rest) > 0 {
		action = strings.ToLower(rest[0])
		rest = rest[1:]
	}
	switch action {
	case "status":
		return c.runPlug(ctx, inv, nil)
	case "ai":
		// mu ai #channel on|off — eligibility: public text channel
		// only (§10.1); back room/mod/feed refused with reason.
		if len(rest) != 2 {
			return "usage: `mu ai #channel on|off`", 400
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		on, ok := onOff(rest[1])
		if !ok {
			return "usage: `mu ai #channel on|off`", 400
		}
		if on {
			if reason := c.aiRoomIneligible(ch); reason != "" {
				return "refused: " + reason, 400
			}
		}
		out, err := c.seamCall(ctx, "POST", "/clown/ai-room",
			map[string]any{"channel_id": ch.ID,
				"state": map[bool]string{true: "on", false: "off"}[on],
				"by":    inv.userID})
		if err != nil {
			return err.Error(), 502
		}
		_ = out
		// visible state: topic suffix + announcement (§10.1)
		c.aiRoomTopic(ctx, ch, on)
		if on {
			_, _, _ = c.svc.discord.do(ctx, "POST",
				"/channels/"+ch.ID+"/messages",
				map[string]any{"content": "mu is awake in here (ai participant) — `mu ai #" +
					ch.Name + " off` via tacitus, or /mu ai off, to sleep it."}, "")
		}
		return fmt.Sprintf("mu ai %s in #%s", rest[1], ch.Name), 200
	case "ai-absurd":
		if len(rest) != 2 {
			return "usage: `mu ai-absurd #channel <0-3>`", 400
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		n, err := strconv.Atoi(rest[1])
		if err != nil || n < 0 || n > 3 {
			return "absurdity must be 0-3", 400
		}
		if _, err := c.seamCall(ctx, "POST", "/clown/ai-room",
			map[string]any{"channel_id": ch.ID, "state": "absurd",
				"absurdity": n, "by": inv.userID}); err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("mu absurdity %d in #%s", n, ch.Name), 200
	case "ai-kill":
		if _, err := c.seamCall(ctx, "POST", "/clown/ai-room",
			map[string]any{"state": "kill", "by": inv.userID}); err != nil {
			return err.Error(), 502
		}
		return "mu ai killed everywhere; latch on until rooms re-enabled one by one.", 200
	case "purge":
		if len(rest) == 0 {
			return "usage: `mu purge <user> [urls|karma|optout|all]`", 400
		}
		uid := strings.Trim(rest[0], "<@!>")
		what := "all"
		if len(rest) > 1 {
			what = strings.ToLower(rest[1])
		}
		out, err := c.seamCall(ctx, "POST", "/clown/purge",
			map[string]any{"user_id": uid, "what": what})
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("purged %s for <@%s>: %v", what, uid, out["counts"]), 200
	case "purge-seed":
		if !c.cooldownExempt(ctx, inv) {
			return "purge-seed is owner/admin only", 403
		}
		out, err := c.seamCall(ctx, "POST", "/clown/purge",
			map[string]any{"what": "seed"})
		if err != nil {
			return err.Error(), 502
		}
		return fmt.Sprintf("tcpbot-seed rows dropped: %v", out["counts"]), 200
	default:
		return "usage: `mu status|ai #channel on|off|ai-absurd #channel <0-3>|ai-kill|purge <user> [what]|purge-seed`", 400
	}
}

// aiRoomIneligible: §3.2/§10.1 computed from overwrites.
func (c *controlCore) aiRoomIneligible(ch guildChannel) string {
	if ch.Type != 0 {
		return "only public text channels are eligible"
	}
	for _, ow := range ch.Overwrites {
		if ow.ID != c.cfg.guildID {
			continue
		}
		deny, _ := strconv.ParseInt(ow.Deny, 10, 64)
		const viewChannel = 1 << 10
		const sendMessages = 1 << 11
		if deny&viewChannel != 0 {
			return "#" + ch.Name + " is not public (@everyone cannot view)"
		}
		if deny&sendMessages != 0 {
			return "#" + ch.Name + " is a feed channel (@everyone cannot send)"
		}
	}
	return ""
}

const aiTopicSuffix = " · mu is awake in here (ai participant) — /mu ai off to sleep it"

func (c *controlCore) aiRoomTopic(ctx context.Context, ch guildChannel, on bool) {
	topic := ch.Topic
	if on && !strings.Contains(topic, "mu is awake in here") {
		topic = truncateRunes(topic+aiTopicSuffix, 1024)
	} else if !on {
		topic = strings.TrimSpace(strings.ReplaceAll(topic, aiTopicSuffix, ""))
	} else {
		return
	}
	_, _, _ = c.svc.discord.do(ctx, "PATCH", "/channels/"+ch.ID,
		map[string]any{"topic": topic}, "mu ai room state")
}

// --- acl view -------------------------------------------------------------------------

func (c *controlCore) runACL(ctx context.Context, inv invoker, rest []string) (string, int) {
	if err := c.refreshCache(ctx); err != nil {
		return "couldn't load roles: " + err.Error(), 502
	}
	c.cacheMu.Lock()
	roles, owner, botPos := c.roles, c.ownerID, c.botRolePos
	c.cacheMu.Unlock()
	if len(rest) > 0 {
		uid := strings.Trim(rest[len(rest)-1], "<@!>")
		roleIDs := c.fetchMemberRoles(ctx, uid)
		byID := map[string]guildRole{}
		for _, r := range roles {
			byID[r.ID] = r
		}
		names := []string{}
		highest := 0
		for _, id := range roleIDs {
			names = append(names, "@"+byID[id].Name)
			if byID[id].Position > highest {
				highest = byID[id].Position
			}
		}
		gate := "refused"
		if uid == owner || highest >= botPos {
			gate = "passes"
		}
		exempt := uid == owner
		for _, n := range names {
			if n == "@admin" {
				exempt = true
			}
		}
		return fmt.Sprintf("<@%s>: roles %s · highest position %d (mine %d) · "+
			"gate %s · cooldown-exempt %v", uid, strings.Join(names, ", "),
			highest, botPos, gate, exempt), 200
	}
	var b strings.Builder
	fmt.Fprintf(&b, "gate: owner always; else role position ≥ mine (%d), mode=%s. "+
		"cooldown-exempt: owner + @admin.\nroles:\n", botPos, c.cfg.gate)
	sorted := append([]guildRole{}, roles...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Position > sorted[j].Position
	})
	for _, r := range sorted {
		fmt.Fprintf(&b, "@%s pos%d\n", r.Name, r.Position)
	}
	return strings.TrimSpace(b.String()), 200
}

// --- poll / votes -----------------------------------------------------------------------

func (c *controlCore) runPoll(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) > 0 && strings.ToLower(rest[0]) == "results" {
		rest = rest[1:]
		if len(rest) != 2 {
			return "usage: `poll results #channel <message_id>`", 400
		}
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		raw, status, err := c.svc.discord.do(ctx, "GET",
			"/channels/"+ch.ID+"/messages/"+rest[1], nil, "")
		if err != nil {
			return "poll read failed: " + err.Error(), status
		}
		var msg struct {
			Poll *struct {
				Question struct {
					Text string `json:"text"`
				} `json:"question"`
				Answers []struct {
					AnswerID  int `json:"answer_id"`
					PollMedia struct {
						Text string `json:"text"`
					} `json:"poll_media"`
				} `json:"answers"`
				Results *struct {
					AnswerCounts []struct {
						ID    int `json:"id"`
						Count int `json:"count"`
					} `json:"answer_counts"`
				} `json:"results"`
			} `json:"poll"`
		}
		if json.Unmarshal(raw, &msg) != nil || msg.Poll == nil {
			return "that message has no poll", 400
		}
		counts := map[int]int{}
		if msg.Poll.Results != nil {
			for _, ac := range msg.Poll.Results.AnswerCounts {
				counts[ac.ID] = ac.Count
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "poll: %s\n", msg.Poll.Question.Text)
		for _, a := range msg.Poll.Answers {
			fmt.Fprintf(&b, "- %s: %d vote(s)\n", a.PollMedia.Text,
				counts[a.AnswerID])
		}
		return strings.TrimSpace(b.String()), 200
	}
	// create: [create] [#channel] "question" opt1 opt2… (slash:
	// create <#chan> "question" "a,b,c")
	if len(rest) > 0 && strings.ToLower(rest[0]) == "create" {
		rest = rest[1:]
	}
	targetID, targetName := inv.channelID, "here"
	if len(rest) > 0 && (strings.HasPrefix(rest[0], "#") ||
		strings.HasPrefix(rest[0], "<#")) {
		ch, err := c.resolveChannel(ctx, rest[0])
		if err != nil {
			return err.Error(), 400
		}
		targetID, targetName, rest = ch.ID, "#"+ch.Name, rest[1:]
	}
	if len(rest) < 3 {
		return "usage: `poll \"question\" option1 option2 [more…]`", 400
	}
	question := rest[0]
	var options []string
	if len(rest) == 2 && strings.Contains(rest[1], ",") {
		for _, o := range strings.Split(rest[1], ",") {
			if o = strings.TrimSpace(o); o != "" {
				options = append(options, o)
			}
		}
	} else {
		options = rest[1:]
	}
	if len(options) < 2 || len(options) > 10 {
		return "polls need 2-10 options", 400
	}
	answers := []map[string]any{}
	for _, o := range options {
		answers = append(answers, map[string]any{
			"poll_media": map[string]any{"text": truncateRunes(o, 55)}})
	}
	raw, status, err := c.svc.discord.do(ctx, "POST",
		"/channels/"+targetID+"/messages",
		map[string]any{"poll": map[string]any{
			"question":          map[string]any{"text": truncateRunes(question, 300)},
			"answers":           answers,
			"duration":          24,
			"allow_multiselect": false,
		}}, c.reason(inv))
	if err != nil {
		return "poll failed: " + err.Error(), status
	}
	var msg struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &msg)
	return fmt.Sprintf("poll posted in %s (message %s; "+
		"`poll results #%s %s` for the tally)", targetName, msg.ID,
		strings.TrimPrefix(targetName, "#"), msg.ID), 200
}

func (c *controlCore) runVotes(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) == 0 {
		return "usage: `votes <user>`", 400
	}
	uid := strings.Trim(rest[0], "<@!>")
	out, err := c.seamCall(ctx, "GET", "/clown/karma?user_id="+uid, nil)
	if err != nil {
		return err.Error() + ". " + c.flavor(ctx, "excuse", inv, "votes"), 502
	}
	return fmt.Sprintf("<@%s>: score %v (%v voters)", uid, out["score"],
		out["voters"]), 200
}

// --- art hide ----------------------------------------------------------------------------

func (c *controlCore) runArt(ctx context.Context, inv invoker, rest []string) (string, int) {
	if len(rest) < 2 || (rest[0] != "hide" && rest[0] != "unhide") {
		return "usage: `art hide|unhide <name>`", 400
	}
	name := strings.Join(rest[1:], " ")
	out, err := c.seamCall(ctx, "POST", "/clown/art-hide",
		map[string]any{"name": name, "hide": rest[0] == "hide",
			"by": inv.userID})
	if err != nil {
		return err.Error(), 502
	}
	word := "hidden"
	if rest[0] == "unhide" {
		word = "unhidden"
	}
	return fmt.Sprintf("art %q %s (changed=%v)", name, word, out["changed"]), 200
}

// --- np (§5 faithful: silence when idle/stale/unreachable) --------------------------------

type npState struct {
	OK        bool `json:"ok"`
	IsPlaying bool `json:"is_playing"`
	Stale     bool `json:"stale"`
	Track     *struct {
		Title     string `json:"title"`
		Artist    string `json:"artist"`
		ShortURL  string `json:"short_url"`
		ListenURL string `json:"listen_url"`
	} `json:"track"`
}

// npLine returns "" for silence — caller must not post anything.
func (c *controlCore) npLine(ctx context.Context, link bool) string {
	req, err := http.NewRequestWithContext(ctx, "GET", c.cfg.npURL, nil)
	if err != nil {
		return ""
	}
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	var st npState
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st) != nil {
		return ""
	}
	if !st.OK || !st.IsPlaying || st.Stale || st.Track == nil ||
		st.Track.Title == "" {
		return ""
	}
	line := "♪ NP: " + st.Track.Title
	if st.Track.Artist != "" {
		line += " - " + st.Track.Artist
	}
	if link {
		u := st.Track.ShortURL
		if u == "" {
			u = st.Track.ListenURL
		}
		if strings.HasPrefix(u, "/") {
			u = "https://tunes.casuconsulto.click" + u
		}
		if u != "" {
			line += " · " + u
		}
	}
	return line
}

// --- event seam (§7.2): failures -> excuse, wins -> success -------------------------------

type eventPayload struct {
	Kind      string `json:"kind"` // failure|success|excuse
	Source    string `json:"source"`
	Summary   string `json:"summary"`
	ChannelID string `json:"channel_id"`
	Exempt    bool   `json:"exempt"`
	Join      bool   `json:"join"`
}

// emitEvent posts the factual line always; the phrase rides only
// when the seam's rate caps allow (or mu asleep: fallback phrase,
// factual line still first — an excuse is never the only signal).
func (c *controlCore) emitEvent(ctx context.Context, ev eventPayload) (bool, string) {
	kind := "success"
	if ev.Kind == "failure" || ev.Kind == "excuse" {
		kind = "excuse"
	}
	channelID := ev.ChannelID
	if channelID == "" {
		channelID = c.cfg.botLogID
	}
	line := ev.Summary
	phrase := ""
	out, err := c.seamCall(ctx, "POST", "/clown/event", map[string]any{
		"kind": kind, "source": ev.Source, "summary": ev.Summary,
		"channel_id": channelID, "exempt": ev.Exempt, "join": ev.Join,
		"ctx": map[string]any{"cmd": ev.Source},
	})
	if err != nil {
		phrase = fallbackExcuses[0]
		if kind == "success" {
			phrase = ""
		}
	} else if out["emit"] == true {
		phrase = fmt.Sprint(out["phrase"])
	}
	if phrase != "" {
		line = strings.TrimSpace(line + " " + phrase)
	}
	_, _, postErr := c.svc.discord.do(ctx, "POST",
		"/channels/"+channelID+"/messages",
		map[string]any{"content": truncateRunes(line, 2000),
			"allowed_mentions": map[string]any{"parse": []string{}}}, "")
	if postErr != nil {
		return false, postErr.Error()
	}
	return phrase != "", line
}

// handleEvent: POST /v1/event, hmac-signed like tools (deploy/test/
// gitlog/ransom emitters). loopback only via main mux binding.
func (c *controlCore) handleEvent(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil || !c.svc.signer.verify(r, body) {
		writeJSON(w, 401, map[string]any{"ok": false, "error": "bad signature"})
		return
	}
	var ev eventPayload
	if json.Unmarshal(body, &ev) != nil || ev.Summary == "" ||
		(ev.Kind != "failure" && ev.Kind != "success" && ev.Kind != "excuse") {
		writeJSON(w, 400, map[string]any{"ok": false,
			"error": "kind failure|success + summary required"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	emitted, line := c.emitEvent(ctx, ev)
	c.audit(invoker{userID: "event:" + ev.Source, surface: "event"},
		"event:"+ev.Kind, ev.Summary, 200, true)
	writeJSON(w, 200, map[string]any{"ok": true, "phrase_emitted": emitted,
		"line": line})
}
