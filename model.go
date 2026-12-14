package main

// model picker (oz dec 14 2026): `model` verb in the tacitus settings
// surface. default stays openai/gpt-oss-20b on groq; oz can swap to
// any chat-capable model the configured endpoint lists, live from the
// provider's /models catalog, without a redeploy or env edit.
//
// precedence: persisted pick (state/control.json, mode 600, survives
// restart + deploy — deploy never overwrites state/) > CHAT_MODEL env
// (bootstrap/default override) > built-in default openai/gpt-oss-20b.
// `model default` clears the pick, landing on env-or-built-in.
// provider swap stays env (CHAT_API_BASE/CHAT_API_KEY, any
// openai-compatible endpoint); the picker lists models for the
// configured endpoint only — multi-provider picking is out of scope.
//
// setting a model is not destructive: no confirm, same as hail/feed
// toggles. it is gated + audit-logged like every config verb, easily
// reversible (`model default`), and touches nothing in the guild.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const defaultChatModel = "openai/gpt-oss-20b"

type modelInfo struct {
	ID               string   `json:"id"`
	ContextWindow    int      `json:"context_window"`
	ContextLength    int      `json:"context_length"`
	Active           *bool    `json:"active"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Pricing          *struct {
		Prompt     json.RawMessage `json:"prompt"`
		Completion json.RawMessage `json:"completion"`
	} `json:"pricing"`
}

func (m modelInfo) contextTokens() int {
	if m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return m.ContextLength
}

// chatCapable filters the provider catalog to text chat models.
// modalities win when the api provides them (groq does: whisper is
// audio-in, orpheus audio-out); id heuristics catch the rest —
// guard/safeguard classifiers are text-in/text-out but not chat.
func chatCapable(m modelInfo) bool {
	if m.Active != nil && !*m.Active {
		return false
	}
	id := strings.ToLower(m.ID)
	for _, bad := range []string{
		"whisper", "tts", "guard", "safeguard", "embed", "moderation",
		"rerank", "transcri", "speech", "orpheus", "playai", "audio",
		"image", "dall-e", "diffusion", "sora", "video", "ocr",
	} {
		if strings.Contains(id, bad) {
			return false
		}
	}
	has := func(list []string, want string) bool {
		for _, x := range list {
			if strings.EqualFold(x, want) {
				return true
			}
		}
		return false
	}
	if len(m.InputModalities) > 0 && !has(m.InputModalities, "text") {
		return false
	}
	if len(m.OutputModalities) > 0 && !has(m.OutputModalities, "text") {
		return false
	}
	return true
}

type modelsCache struct {
	list []modelInfo
	at   time.Time
}

// modelCatalog returns chat-capable models for the configured
// endpoint: live fetch, ttl cache (1h), stale-on-error, and a
// current+default fallback when the endpoint has never answered.
// source names which: live | cache | stale | fallback.
func (c *controlCore) modelCatalog(ctx context.Context) ([]modelInfo, string) {
	ttl := time.Hour
	c.modelsMu.Lock()
	cached := c.models
	c.modelsMu.Unlock()
	if !cached.at.IsZero() && time.Since(cached.at) < ttl {
		return cached.list, "cache"
	}
	fetch := func() ([]modelInfo, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			c.cfg.chat.apiBase+"/models", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("authorization", "Bearer "+c.cfg.chat.apiKey)
		req.Header.Set("user-agent", "casu-discord-admin chat")
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("models %d", resp.StatusCode)
		}
		var out struct {
			Data []modelInfo `json:"data"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		var list []modelInfo
		for _, m := range out.Data {
			if m.ID != "" && chatCapable(m) {
				list = append(list, m)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		return list, nil
	}
	list, err := fetch()
	if err != nil || len(list) == 0 {
		if len(cached.list) > 0 {
			return cached.list, "stale"
		}
		seen := map[string]bool{}
		var fb []modelInfo
		for _, id := range []string{c.currentModel(), c.defaultModel()} {
			if id != "" && !seen[id] {
				seen[id] = true
				fb = append(fb, modelInfo{ID: id})
			}
		}
		return fb, "fallback"
	}
	c.modelsMu.Lock()
	c.models = modelsCache{list: list, at: time.Now()}
	c.modelsMu.Unlock()
	return list, "live"
}

// defaultModel is env CHAT_MODEL when set, else the built-in.
func (c *controlCore) defaultModel() string {
	if c.cfg.chat.model != "" {
		return c.cfg.chat.model
	}
	return defaultChatModel
}

// currentModel is the persisted pick when set, else the default.
func (c *controlCore) currentModel() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.ChatModel != "" {
		return c.state.ChatModel
	}
	return c.defaultModel()
}

func (c *controlCore) setModelPick(id string) {
	c.mu.Lock()
	c.state.ChatModel = id
	c.saveStateLocked()
	c.mu.Unlock()
}

// resolveTurnModel picks the model for one dialogue turn. a persisted
// pick that has vanished from a live/cache catalog falls back to the
// default with a note, never a hard failure; a stale/fallback catalog
// proves nothing, so the pick stands.
func (c *controlCore) resolveTurnModel(ctx context.Context) (string, string) {
	cur := c.currentModel()
	def := c.defaultModel()
	if cur == def {
		return cur, ""
	}
	list, source := c.modelCatalog(ctx)
	if source != "live" && source != "cache" {
		return cur, ""
	}
	for _, m := range list {
		if m.ID == cur {
			return cur, ""
		}
	}
	return def, fmt.Sprintf("note: picked model %s is no longer in the provider catalog; this turn ran on default %s. `model` to pick another.", cur, def)
}

func modelLine(i int, m modelInfo, cur, def string) string {
	marks := ""
	if m.ID == cur {
		marks += " (current)"
	}
	if m.ID == def {
		marks += " (default)"
	}
	extra := ""
	if ctx := m.contextTokens(); ctx > 0 {
		extra += fmt.Sprintf(" · %dk ctx", ctx/1024)
	}
	if m.Pricing != nil {
		price := func(raw json.RawMessage) string {
			s := strings.Trim(string(raw), `"`)
			if s == "" || s == "null" {
				return ""
			}
			return s
		}
		if p, cmpl := price(m.Pricing.Prompt), price(m.Pricing.Completion); p != "" || cmpl != "" {
			extra += fmt.Sprintf(" · $%s/$%s per token in/out", p, cmpl)
		}
	}
	return fmt.Sprintf("%d. `%s`%s%s", i+1, m.ID, marks, extra)
}

// runModelVerb: `model` list · `model <name|number>` set ·
// `model default` reset. unknown names refused with nearest matches.
func (c *controlCore) runModelVerb(ctx context.Context, inv invoker, rest []string) (string, int) {
	cur, def := c.currentModel(), c.defaultModel()
	if len(rest) == 0 {
		list, source := c.modelCatalog(ctx)
		var b strings.Builder
		fmt.Fprintf(&b, "dialogue model: `%s` (default `%s`). available on the configured endpoint (%s catalog):\n",
			cur, def, source)
		for i, m := range list {
			b.WriteString(modelLine(i, m, cur, def) + "\n")
		}
		b.WriteString("`model <name|number>` to swap (next chat turn uses it), `model default` to reset.")
		return b.String(), 200
	}
	if len(rest) != 1 {
		return "usage: `model [name|number|default]`", 400
	}
	if strings.EqualFold(rest[0], "default") {
		was := cur
		c.setModelPick("")
		return fmt.Sprintf("dialogue model reset to default `%s` (was `%s`). next chat turn uses it.", def, was), 200
	}
	list, source := c.modelCatalog(ctx)
	want := rest[0]
	if n, err := strconv.Atoi(want); err == nil {
		if n < 1 || n > len(list) {
			return fmt.Sprintf("no model #%d; `model` lists %d.", n, len(list)), 400
		}
		want = list[n-1].ID
	} else {
		found := false
		for _, m := range list {
			if strings.EqualFold(m.ID, want) {
				want, found = m.ID, true
				break
			}
		}
		if !found {
			type scored struct {
				id string
				d  int
			}
			var near []scored
			for _, m := range list {
				d := levenshtein(strings.ToLower(want), strings.ToLower(m.ID))
				if d <= 6 || strings.Contains(strings.ToLower(m.ID), strings.ToLower(want)) {
					near = append(near, scored{m.ID, d})
				}
			}
			sort.Slice(near, func(i, j int) bool { return near[i].d < near[j].d })
			msg := fmt.Sprintf("unknown model %q on the configured endpoint (%s catalog); nothing changed, still `%s`.", want, source, cur)
			if len(near) > 0 {
				names := []string{}
				for i, s := range near {
					if i >= 3 {
						break
					}
					names = append(names, "`"+s.id+"`")
				}
				msg += " nearest: " + strings.Join(names, ", ") + "."
			}
			return msg + " `model` for the list.", 400
		}
	}
	if want == cur {
		return fmt.Sprintf("dialogue model already `%s`; nothing changed.", cur), 200
	}
	c.setModelPick(want)
	return fmt.Sprintf("dialogue model set to `%s` (was `%s`, default `%s`). persisted across restarts; next chat turn uses it. `model default` resets.",
		want, cur, def), 200
}

// slashModelChoices: catalog ids + default for /tacitus model, only
// when they fit discord's 25-choice cap; nil means free string +
// validation in the verb.
func (c *controlCore) slashModelChoices(ctx context.Context) []string {
	if !c.chatConfigured() {
		return nil
	}
	list, _ := c.modelCatalog(ctx)
	if len(list)+1 > 25 {
		return nil
	}
	choices := []string{"default"}
	for _, m := range list {
		choices = append(choices, m.ID)
	}
	return choices
}
