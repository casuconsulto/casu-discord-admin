package main

// phase 5 mirror tests: colon/dot normalization, anyone-slash np
// silence, owner/admin cooldown exemption, seam-backed verbs,
// reminders, poll, event seam phrase riding, slash cap/group.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func fakeSeam(t *testing.T) *httptest.Server {
	t.Helper()
	signer := newSigner("seam-secret")
	eventCalls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !signer.verify(r, body) {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"bad signature"}`)
			return
		}
		switch r.URL.Path {
		case "/clown/healthz":
			fmt.Fprint(w, `{"ok":true,"intent_ok":true,"guild_gate":true,
				"uptime_s":42,"counts":{"urls":3,"karma_votes":9,
				"opt_outs":1,"art_captures":2,"art_hidden":0,
				"flavor":{"excuse":10,"success":7}},
				"ai":{"rooms":[],"killed":false},"throttle":{}}`)
		case "/clown/flavor":
			fmt.Fprint(w, `{"phrase":"the void did it"}`)
		case "/clown/flavor/add":
			fmt.Fprint(w, `{"inserted":true}`)
		case "/clown/event":
			eventCalls++
			if eventCalls == 1 {
				fmt.Fprint(w, `{"emit":true,"phrase":"classic."}`)
			} else {
				fmt.Fprint(w, `{"emit":false,"reason":"channel-cap"}`)
			}
		case "/clown/url":
			fmt.Fprint(w, `{"rows":[{"url":"https://example.com/a",
				"channel_id":"c-general","seen_count":2}],"total":1}`)
		case "/clown/throttle", "/clown/throttle/reset":
			fmt.Fprint(w, `{"throttle":{"markov":{"cooldown_s":"60"}},
				"removed":1}`)
		case "/clown/ai-room", "/clown/purge", "/clown/art-hide":
			fmt.Fprint(w, `{"ai":{"rooms":[],"killed":false},
				"counts":{"urls":1},"changed":true}`)
		case "/clown/karma":
			fmt.Fprint(w, `{"score":12,"voters":4}`)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"error":"unknown"}`)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func mirrorCore(t *testing.T, calls *[]string) *controlCore {
	t.Helper()
	c := testCore(t, calls)
	seam := fakeSeam(t)
	c.cfg.clownSeamURL = seam.URL
	c.cfg.clownSeamSecret = "seam-secret"
	return c
}

func TestNormalizeColonDot(t *testing.T) {
	cases := map[string]string{
		":np":            "np",
		":np.link":       "np link",
		":excuse.add hi": "excuse add hi",
		":plug.commands": "plug commands",
		":commands url":  "commands url",
		"np.link":        "np link",
		":emoji:":        ":emoji:",
	}
	for in, want := range cases {
		if got := normalizeMirrorInput(in); got != want {
			t.Errorf("normalize %q = %q, want %q", in, got, want)
		}
	}
}

func TestSlashCapAndOpsGroup(t *testing.T) {
	defs := slashCommandDefs()
	var tacitus map[string]any
	for _, d := range defs {
		if d["name"] == "tacitus" {
			tacitus = d
		}
	}
	subs := tacitus["options"].([]map[string]any)
	if len(subs) > 25 {
		t.Fatalf("slash subcommands %d > discord cap 25", len(subs))
	}
	foundOps, foundNP := false, false
	for _, s := range subs {
		if s["name"] == "ops" {
			foundOps = true
			if len(s["options"].([]map[string]any)) > 25 {
				t.Fatal("ops group over cap")
			}
		}
		if s["name"] == "np" {
			foundNP = true
		}
	}
	if !foundOps || !foundNP {
		t.Fatalf("ops=%v np=%v in %v", foundOps, foundNP, subs)
	}
	// nested /tacitus ops throttle set markov cooldown_s 60
	var in interaction
	raw := `{"data":{"name":"tacitus","options":[{"name":"ops","type":2,
		"options":[{"name":"throttle","type":1,"options":[
		{"name":"action","type":3,"value":"set"},
		{"name":"target","type":3,"value":"markov"},
		{"name":"param","type":3,"value":"cooldown_s"},
		{"name":"value","type":3,"value":"60"}]}]}]}}`
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	input, _, err := slashToKeyword(in)
	if err != nil || input != "throttle set markov cooldown_s 60" {
		t.Fatalf("slashToKeyword = %q, %v", input, err)
	}
}

func TestNPSilenceAndAnyoneSlash(t *testing.T) {
	var calls []string
	c := mirrorCore(t, &calls)
	idle := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ok":true,"is_playing":false,"stale":false,
				"track":{"title":"x","artist":"y"}}`)
		}))
	defer idle.Close()
	c.cfg.npURL = idle.URL
	ctx := context.Background()
	member := invoker{userID: "u2", username: "mem",
		roleIDs: []string{"r-member"}, surface: "slash", channelID: "c-general"}
	// anyone slash, idle = faithful silence (empty reply)
	if res := c.execute(ctx, member, ":np", false); res.reply != "" {
		t.Fatalf("idle np reply = %q, want silence", res.reply)
	}
	// per-verb cooldown for member…
	if res := c.execute(ctx, member, "np", false); !strings.Contains(
		res.reply, "cooldown") {
		t.Fatalf("second np = %q, want cooldown", res.reply)
	}
	// …owner exempt from all cooldowns/rate limits
	for i := 0; i < 3; i++ {
		inv := ownerInv
		inv.surface = "slash"
		if res := c.execute(ctx, inv, ":np.link", false); res.reply != "" {
			t.Fatalf("owner np %d = %q, want silence not cooldown", i, res.reply)
		}
	}
	// playing + link variant
	playing := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ok":true,"is_playing":true,"stale":false,
				"track":{"title":"song","artist":"ozmos",
				"short_url":"/listen/abc/","listen_url":"/listen/x/"}}`)
		}))
	defer playing.Close()
	c.cfg.npURL = playing.URL
	if line := c.npLine(ctx, true); line !=
		"♪ NP: song - ozmos · https://tunes.casuconsulto.click/listen/abc/" {
		t.Fatalf("np line = %q", line)
	}
	// unreachable = silence
	c.cfg.npURL = "http://127.0.0.1:1/now"
	if line := c.npLine(ctx, false); line != "" {
		t.Fatalf("unreachable np = %q, want silence", line)
	}
}

func TestOwnerAdminExemptRateLimit(t *testing.T) {
	var calls []string
	c := mirrorCore(t, &calls)
	ctx := context.Background()
	// member slash help: anyone, but rate-limited at 20/min
	member := invoker{userID: "u9", username: "mem",
		roleIDs: []string{"r-member"}, surface: "slash", channelID: "c-general"}
	limited := false
	for i := 0; i < 30; i++ {
		// clear per-verb cooldown so only the rate limit speaks
		c.mu.Lock()
		c.verbCool = map[string]time.Time{}
		c.mu.Unlock()
		if strings.Contains(c.execute(ctx, member, "help", false).reply,
			"rate limit") {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("member never rate-limited")
	}
	// owner: 30 helps, never limited
	for i := 0; i < 30; i++ {
		inv := ownerInv
		inv.surface = "slash"
		if strings.Contains(c.execute(ctx, inv, "help", false).reply,
			"rate limit") {
			t.Fatal("owner rate-limited; exemption broken")
		}
	}
	// admin role exempt check itself
	admin := invoker{userID: "u3", roleIDs: []string{"r-admin"},
		surface: "slash"}
	if !c.cooldownExempt(ctx, admin) {
		t.Fatal("admin not cooldown-exempt")
	}
	if c.cooldownExempt(ctx, member) {
		t.Fatal("member wrongly exempt")
	}
}

func TestSeamVerbs(t *testing.T) {
	var calls []string
	c := mirrorCore(t, &calls)
	ctx := context.Background()
	checks := []struct{ in, want string }{
		{"plug", "mu modules"},
		{"throttle", "markov"},
		{"throttle set markov cooldown_s 60", "throttle markov cooldown_s=60"},
		{"throttle toggle art", "enabled=0"},
		{"throttle reset markov", "reset"},
		{"url find example", "https://example.com/a"},
		{"url list", "https://example.com/a"},
		{"excuse", "the void did it"},
		{"excuse add a new one", "(added)"},
		{":success", "the void did it"},
		{"mu status", "mu modules"},
		{"mu ai #general on", "mu ai on in #general"},
		{"mu ai-absurd #general 3", "absurdity 3"},
		{"votes <@u7>", "score 12"},
		{"art hide some-piece", "hidden"},
		{"acl", "cooldown-exempt"},
		{"commands throttle", "throttle"},
		{"poll \"ship it?\" yes no", "poll posted"},
	}
	for _, tc := range checks {
		res := c.execute(ctx, ownerInv, tc.in, false)
		if res.needsConfirm {
			res = c.execute(ctx, ownerInv, "confirm", false)
		}
		if !strings.Contains(res.reply, tc.want) {
			t.Errorf("%q reply = %q, want contains %q", tc.in, res.reply, tc.want)
		}
	}
	// ai room ineligible: git-log feed channel refused
	res := c.execute(ctx, ownerInv, "mu ai #git-log on", false)
	if !strings.Contains(res.reply, "refused") {
		t.Errorf("feed ai enable = %q, want refused", res.reply)
	}
	// mu kill is confirm-gated
	res = c.execute(ctx, ownerInv, "mu ai-kill", false)
	if !res.needsConfirm {
		t.Errorf("ai-kill should pend confirm: %+v", res)
	}
	res = c.execute(ctx, ownerInv, "confirm", false)
	if !strings.Contains(res.reply, "killed") {
		t.Errorf("ai-kill confirm = %q", res.reply)
	}
	// say cross-channel confirm-gated
	res = c.execute(ctx, ownerInv, "say #general hello room", false)
	if !res.needsConfirm {
		t.Errorf("say cross-channel should pend: %+v", res)
	}
}

func TestReminders(t *testing.T) {
	var calls []string
	c := mirrorCore(t, &calls)
	ctx := context.Background()
	res := c.execute(ctx, ownerInv, "remind in 2h water the plants", false)
	if !strings.Contains(res.reply, "water the plants") ||
		!strings.Contains(res.reply, "dm due") {
		t.Fatalf("remind add = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "remind buy cables", false)
	if !strings.Contains(res.reply, "buy cables") {
		t.Fatalf("remind plain = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "remind list", false)
	if !strings.Contains(res.reply, "water the plants") ||
		!strings.Contains(res.reply, "buy cables") {
		t.Fatalf("remind list = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "remind rm /cables/", false)
	if !strings.Contains(res.reply, "removed 1") {
		t.Fatalf("remind rm = %q", res.reply)
	}
	// due parse conservative: garbage duration = no due, text kept
	due, body := parseDue("in xyz do thing", time.Now())
	if !due.IsZero() || body != "in xyz do thing" {
		t.Fatalf("parseDue garbage = %v %q", due, body)
	}
}

func TestEventSeamPhraseRidesFactual(t *testing.T) {
	var calls []string
	c := mirrorCore(t, &calls)
	ctx := context.Background()
	emitted, line := c.emitEvent(ctx, eventPayload{
		Kind: "failure", Source: "deploy",
		Summary: "deploy failed: token not observed."})
	if !emitted || line != "deploy failed: token not observed. classic." {
		t.Fatalf("event1 emitted=%v line=%q", emitted, line)
	}
	// capped: factual line still posts, no phrase
	emitted, line = c.emitEvent(ctx, eventPayload{
		Kind: "failure", Source: "deploy",
		Summary: "deploy failed again."})
	if emitted || line != "deploy failed again." {
		t.Fatalf("event2 emitted=%v line=%q", emitted, line)
	}
	// unsigned event endpoint refused
	req := httptest.NewRequest("POST", "/v1/event",
		strings.NewReader(`{"kind":"failure","summary":"x"}`))
	rec := httptest.NewRecorder()
	c.svc.signer = newSigner("admin-secret")
	c.handleEvent(rec, req)
	if rec.Code != 401 {
		t.Fatalf("unsigned event code = %d", rec.Code)
	}
}

func TestMuAsleepDegrades(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	c.cfg.clownSeamSecret = "" // seam off
	res := c.execute(context.Background(), ownerInv, "plug", false)
	if !strings.Contains(res.reply, "mu: asleep") {
		t.Fatalf("plug asleep = %q", res.reply)
	}
	res = c.execute(context.Background(), ownerInv, "excuse", false)
	if !strings.Contains(res.reply, "mu is asleep") &&
		!strings.Contains(res.reply, "unplugged") &&
		!strings.Contains(res.reply, "clown store") {
		t.Fatalf("excuse asleep = %q", res.reply)
	}
}

func TestSlashRequiredOptionsFirst(t *testing.T) {
	// discord rejects registration when a required option follows an
	// optional one (live failure dec 14 phase5 deploy).
	var walk func(opts []map[string]any, path string)
	walk = func(opts []map[string]any, path string) {
		seenOptional := false
		for _, o := range opts {
			if o["type"] == 1 || o["type"] == 2 {
				if sub, ok := o["options"].([]map[string]any); ok {
					walk(sub, path+"/"+o["name"].(string))
				}
				continue
			}
			if o["required"] == true && seenOptional {
				t.Errorf("%s: required %v after optional", path, o["name"])
			}
			if o["required"] != true {
				seenOptional = true
			}
		}
	}
	for _, d := range slashCommandDefs() {
		if opts, ok := d["options"].([]map[string]any); ok {
			walk(opts, d["name"].(string))
		}
	}
}
