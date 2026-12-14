package main

// http interactions endpoint (CONTROL-SPEC.md phase 1): discord posts
// signed interaction payloads; verify ed25519 over timestamp+body
// against the application public key on every request, reject stale
// timestamps, guild allowlist before parse. public key is public —
// env DISCORD_PUBLIC_KEY, set from oz's portal paste. until it is set
// the endpoint 503s (fail closed, nothing unverified executes).

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type interaction struct {
	ID        string `json:"id"`
	Type      int    `json:"type"` // 1 ping, 2 command, 3 component
	Token     string `json:"token"`
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
	Member    *struct {
		Roles []string `json:"roles"`
		User  struct {
			ID       string `json:"id"`
			Username string `json:"username"`
			Bot      bool   `json:"bot"`
		} `json:"user"`
	} `json:"member"`
	Data *struct {
		Name     string `json:"name"`
		CustomID string `json:"custom_id"`
		Options  []struct {
			Name    string            `json:"name"`
			Type    int               `json:"type"`
			Value   json.RawMessage   `json:"value"`
			Options []json.RawMessage `json:"options"`
		} `json:"options"`
	} `json:"data"`
}

type subOption struct {
	Name  string          `json:"name"`
	Type  int             `json:"type"`
	Value json.RawMessage `json:"value"`
}

// verifyInteraction checks signature + freshness. exported shape for tests.
func verifyInteraction(pub ed25519.PublicKey, sigHex, timestamp string, body []byte, now time.Time) bool {
	if len(pub) != ed25519.PublicKeySize {
		return false
	}
	sig, err := hex.DecodeString(sigHex)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if d := now.Unix() - ts; d > 300 || d < -300 {
		return false
	}
	return ed25519.Verify(pub, append([]byte(timestamp), body...), sig)
}

func (c *controlCore) publicKey() (ed25519.PublicKey, error) {
	if c.cfg.publicKeyHex == "" {
		return nil, fmt.Errorf("DISCORD_PUBLIC_KEY not set")
	}
	b, err := hex.DecodeString(c.cfg.publicKeyHex)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("DISCORD_PUBLIC_KEY malformed")
	}
	return ed25519.PublicKey(b), nil
}

func (c *controlCore) handleInteractions(w http.ResponseWriter, r *http.Request) {
	pub, err := c.publicKey()
	if err != nil {
		writeJSON(w, 503, map[string]any{"error": "interactions not configured: " + err.Error()})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "unreadable body"})
		return
	}
	if !verifyInteraction(pub, r.Header.Get("X-Signature-Ed25519"),
		r.Header.Get("X-Signature-Timestamp"), body, time.Now()) {
		c.mu.Lock()
		c.sigFails++
		c.mu.Unlock()
		writeJSON(w, 401, map[string]any{"error": "bad signature"})
		return
	}
	var in interaction
	if err := json.Unmarshal(body, &in); err != nil {
		writeJSON(w, 400, map[string]any{"error": "bad payload"})
		return
	}
	if in.Type == 1 { // ping, only after verification
		writeJSON(w, 200, map[string]any{"type": 1})
		return
	}
	if in.GuildID != c.cfg.guildID {
		// cult server and anywhere else: refused + audited, even
		// though the bot is administrator there.
		uid := ""
		if in.Member != nil {
			uid = in.Member.User.ID
		}
		c.audit(invoker{userID: uid, surface: "slash"}, "guild-refused",
			"guild "+in.GuildID, 403, false)
		writeJSON(w, 200, ephemeralReply("not for this server."))
		return
	}
	if in.Member == nil {
		writeJSON(w, 200, ephemeralReply("guild context required."))
		return
	}
	inv := invoker{
		userID: in.Member.User.ID, username: in.Member.User.Username,
		roleIDs: in.Member.Roles, surface: "slash", channelID: in.ChannelID,
	}
	switch in.Type {
	case 3: // component (confirm button)
		if in.Data != nil && in.Data.CustomID == "control-confirm" {
			res := c.confirmButton(r.Context(), inv)
			writeJSON(w, 200, map[string]any{"type": 7, "data": map[string]any{
				"content": res.reply, "components": []any{}}})
			return
		}
		writeJSON(w, 200, ephemeralReply("unknown component."))
	case 2: // slash command
		input, isConfig, err := slashToKeyword(in)
		if err != nil {
			writeJSON(w, 200, ephemeralReply(err.Error()))
			return
		}
		// defer (type 5) inside the 3s window; execute + edit followup.
		flags := 64
		if isConfig {
			flags = 0
		}
		writeJSON(w, 200, map[string]any{"type": 5, "data": map[string]any{"flags": flags}})
		go c.followup(in, inv, input)
	default:
		writeJSON(w, 200, ephemeralReply("unsupported interaction."))
	}
}

func ephemeralReply(content string) map[string]any {
	return map[string]any{"type": 4, "data": map[string]any{"content": content, "flags": 64}}
}

// followup executes and edits the deferred original response. confirm
// buttons ride along when a destructive verb is pending.
func (c *controlCore) followup(in interaction, inv invoker, input string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res := c.execute(ctx, inv, input, false)
	if res.reply == "" && !res.needsConfirm {
		// faithful silence (np idle): remove the deferred reply.
		_, _, _ = c.svc.discord.do(ctx, "DELETE",
			"/webhooks/"+c.cfg.appID+"/"+in.Token+"/messages/@original",
			nil, "")
		return
	}
	body := map[string]any{"content": truncateRunes(res.reply, 2000)}
	if res.needsConfirm {
		body["components"] = []any{map[string]any{
			"type": 1,
			"components": []any{map[string]any{
				"type": 2, "style": 4, "label": "confirm",
				"custom_id": "control-confirm",
			}},
		}}
	}
	path := "/webhooks/" + c.cfg.appID + "/" + in.Token + "/messages/@original"
	if _, _, err := c.svc.discord.do(ctx, "PATCH", path, body, ""); err != nil {
		log.Printf("control: followup edit failed: %v", err)
	}
}

// slashToKeyword reconstructs the exact keyword input from a slash
// invocation so both surfaces share one parser. /config is the alias.
func slashToKeyword(in interaction) (string, bool, error) {
	if in.Data == nil {
		return "", false, fmt.Errorf("no command data")
	}
	if in.Data.Name == "config" {
		return "config", true, nil
	}
	if in.Data.Name != "tacitus" || len(in.Data.Options) == 0 {
		return "", false, fmt.Errorf("unknown command")
	}
	sub := in.Data.Options[0]
	if sub.Name == "ops" {
		// /tacitus ops <verb>: subcommand group (25-cap, phase 5)
		if len(sub.Options) == 0 {
			return "", false, fmt.Errorf("unknown subcommand")
		}
		var inner struct {
			Name    string            `json:"name"`
			Options []json.RawMessage `json:"options"`
		}
		if json.Unmarshal(sub.Options[0], &inner) != nil {
			return "", false, fmt.Errorf("unknown subcommand")
		}
		sub.Name, sub.Options = inner.Name, inner.Options
	}
	var verb *verbDef
	for i := range verbTable {
		if verbTable[i].slashName == sub.Name {
			verb = &verbTable[i]
			break
		}
	}
	if verb == nil {
		return "", false, fmt.Errorf("unknown subcommand %q", sub.Name)
	}
	opts := map[string]json.RawMessage{}
	for _, raw := range sub.Options {
		var o subOption
		if json.Unmarshal(raw, &o) == nil {
			opts[o.Name] = o.Value
		}
	}
	// ask text is verbatim: no quoting/tokenizing round-trip, the
	// keyword form is exactly "ask tacitus <text as typed>".
	if verb.name == "chat" {
		for _, raw := range sub.Options {
			var o subOption
			if json.Unmarshal(raw, &o) == nil && o.Name == "text" {
				var text string
				_ = json.Unmarshal(o.Value, &text)
				return "chat " + text, false, nil
			}
		}
		return "", false, fmt.Errorf("chat needs text")
	}
	if verb.name == "ask tacitus" {
		for _, raw := range sub.Options {
			var o subOption
			if json.Unmarshal(raw, &o) == nil && o.Name == "text" {
				var text string
				_ = json.Unmarshal(o.Value, &text)
				return "ask tacitus " + text, false, nil
			}
		}
		return "", false, fmt.Errorf("ask needs text")
	}
	parts := []string{verb.name}
	for _, def := range verb.slashOpts {
		raw, ok := opts[def.name]
		if !ok {
			continue
		}
		switch def.typ {
		case 5: // boolean (np link)
			var b bool
			_ = json.Unmarshal(raw, &b)
			if b {
				parts = append(parts, def.name)
			}
		case 6: // user
			var id string
			_ = json.Unmarshal(raw, &id)
			parts = append(parts, "<@"+id+">")
		case 7: // channel
			var id string
			_ = json.Unmarshal(raw, &id)
			parts = append(parts, "<#"+id+">")
		case 8: // role
			var id string
			_ = json.Unmarshal(raw, &id)
			parts = append(parts, "<@&"+id+">")
		case 4: // integer
			parts = append(parts, string(raw))
		default:
			var s string
			_ = json.Unmarshal(raw, &s)
			if strings.Contains(s, " ") {
				s = strconv.Quote(s)
			}
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " "), verb.name == "config", nil
}

// slashCommandDefs generates registration payloads from the verb table
// so slash and keyword grammar cannot drift.
func slashCommandDefs() []map[string]any { return slashCommandDefsWithModels(nil) }

// slashCommandDefsWithModels injects live catalog choices into the
// /tacitus model option when they fit discord's 25-choice cap
// (model.go); nil choices = free string + verb-side validation.
func slashCommandDefsWithModels(modelChoices []string) []map[string]any {
	subs := []map[string]any{}
	opsSubs := []map[string]any{}
	for _, v := range verbTable {
		if v.name == "token" {
			// token presentation is private-thread only; a slash form
			// would ride interaction payloads. no subcommand, by design.
			continue
		}
		sub := map[string]any{
			"name": v.slashName, "description": v.desc, "type": 1,
		}
		if len(v.slashOpts) > 0 {
			opts := []map[string]any{}
			for _, o := range v.slashOpts {
				opt := map[string]any{
					"name": o.name, "description": o.desc,
					"type": o.typ, "required": o.required,
				}
				choiceVals := o.choices
				if v.name == "model" && len(modelChoices) > 0 {
					choiceVals = modelChoices
				}
				if len(choiceVals) > 0 {
					choices := []map[string]any{}
					for _, ch := range choiceVals {
						choices = append(choices, map[string]any{"name": ch, "value": ch})
					}
					opt["choices"] = choices
				}
				opts = append(opts, opt)
			}
			sub["options"] = opts
		}
		if opsGroup[v.name] {
			opsSubs = append(opsSubs, sub)
		} else {
			subs = append(subs, sub)
		}
	}
	subs = append(subs, map[string]any{
		"name": "ops", "description": "operator mirror verbs (phase 5)",
		"type": 2, "options": opsSubs})
	return []map[string]any{
		{"name": "tacitus", "description": "keyword config surface (role-gated, audit-logged)",
			"type": 1, "options": subs},
		{"name": "config", "description": "open your private config thread", "type": 1},
	}
}

// registerSlashCommands bulk-overwrites guild commands (idempotent).
// guild-scoped to casuconsulto only; no global surface.
func (c *controlCore) registerSlashCommands(ctx context.Context) error {
	path := "/applications/" + c.cfg.appID + "/guilds/" + c.cfg.guildID + "/commands"
	_, _, err := c.svc.discord.do(ctx, "PUT", path,
		slashCommandDefsWithModels(c.slashModelChoices(ctx)),
		"discord control surface")
	return err
}
