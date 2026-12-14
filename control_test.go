package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fake discord: roles (tacitus pos2, admin pos1, member pos1), guild
// owner "owner1", channels general/git-log, member fetch for bot.
func fakeControlDiscord(t *testing.T, calls *[]string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	record := func(r *http.Request) {
		*calls = append(*calls, r.Method+" "+r.URL.Path)
	}
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/roles", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `[
			{"id":"`+defaultControlGuildID+`","name":"@everyone","position":0,"color":0},
			{"id":"r-admin","name":"admin","position":1,"color":0},
			{"id":"r-member","name":"member","position":1,"color":0},
			{"id":"r-tacitus","name":"tacitus","position":2,"color":0,"managed":true}]`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID, func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"id":"`+defaultControlGuildID+`","owner_id":"owner1"}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/members/"+defaultAppID, func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{"roles":["r-tacitus"]}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/channels", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `[
			{"id":"c-general","name":"general","type":0,"permission_overwrites":[]},
			{"id":"c-gitlog","name":"git-log","type":15,"topic":"feed","permission_overwrites":[
				{"id":"`+defaultControlGuildID+`","type":0,"allow":"0","deny":"377957124096"}]}]`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testCore(t *testing.T, calls *[]string) *controlCore {
	t.Helper()
	fake := fakeControlDiscord(t, calls)
	audit, _ := openAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	svc := &service{discord: newDiscordClient(fake.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	cfg.controlSecret = ""
	return newControlCore(svc, cfg)
}

var ownerInv = invoker{userID: "owner1", username: "oz", surface: "thread", channelID: "t1"}

func TestGateRefusalAndOwnerPass(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	ctx := context.Background()
	// member role pos1 < tacitus pos2: refused, nothing executed.
	res := c.execute(ctx, invoker{userID: "u2", roleIDs: []string{"r-member"}, surface: "thread"}, "lock #general", false)
	if !strings.Contains(res.reply, "not for you") {
		t.Fatalf("member lock reply = %q", res.reply)
	}
	for _, call := range calls {
		if strings.Contains(call, "PUT") {
			t.Fatalf("denied command still executed: %v", calls)
		}
	}
	// owner passes.
	res = c.execute(ctx, ownerInv, "lock #general", false)
	if !strings.Contains(res.reply, "locked #general") {
		t.Fatalf("owner lock reply = %q", res.reply)
	}
	// already-locked is a no-op reply.
	res = c.execute(ctx, ownerInv, "lock #git-log", false)
	if !strings.Contains(res.reply, "already locked") {
		t.Fatalf("relock reply = %q", res.reply)
	}
}

func TestConfirmFlow(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	ctx := context.Background()
	res := c.execute(ctx, ownerInv, "unlock #git-log", false)
	if !res.needsConfirm || !strings.Contains(res.reply, "pending") {
		t.Fatalf("unlock should pend: %+v", res)
	}
	for _, call := range calls {
		if strings.HasPrefix(call, "DELETE") {
			t.Fatal("destructive executed before confirm")
		}
	}
	// a different command cancels the pending one.
	c.execute(ctx, ownerInv, "status", false)
	res = c.execute(ctx, ownerInv, "confirm", false)
	if !strings.Contains(res.reply, "nothing pending") {
		t.Fatalf("confirm after cancel = %q", res.reply)
	}
	// fresh pending + confirm executes exactly once.
	c.execute(ctx, ownerInv, "unlock #git-log", false)
	res = c.execute(ctx, ownerInv, "confirm", false)
	if !strings.Contains(res.reply, "unlocked #git-log") {
		t.Fatalf("confirmed unlock = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "confirm", false)
	if !strings.Contains(res.reply, "nothing pending") {
		t.Fatalf("second confirm = %q", res.reply)
	}
}

func TestUnknownVerbSuggestions(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	res := c.execute(context.Background(), ownerInv, "lok #general", false)
	if !strings.Contains(res.reply, "unknown verb") || !strings.Contains(res.reply, "lock") {
		t.Fatalf("suggestion reply = %q", res.reply)
	}
	if !strings.Contains(res.reply, "nothing executed") {
		t.Fatalf("must state nothing executed: %q", res.reply)
	}
}

func TestParserAndVerbs(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	ctx := context.Background()
	if got := tokenize(`topic #general "hello world" x`); len(got) != 4 || got[2] != "hello world" {
		t.Fatalf("tokenize = %v", got)
	}
	res := c.execute(ctx, ownerInv, "help lock", false)
	if !strings.Contains(res.reply, "lock #channel") {
		t.Fatalf("help lock = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "role name @member admin", false)
	// destructive: pends first; confirm then refuses the collision.
	if !res.needsConfirm {
		t.Fatalf("role name should pend: %+v", res)
	}
	res = c.execute(ctx, ownerInv, "confirm", false)
	if !strings.Contains(res.reply, "refusing rename") {
		t.Fatalf("collision refusal = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "hail text no placeholder here", false)
	if !strings.Contains(res.reply, "{user}") {
		t.Fatalf("hail text validation = %q", res.reply)
	}
	res = c.execute(ctx, ownerInv, "lock #nonexistent", false)
	if !strings.Contains(res.reply, "no channel named") {
		t.Fatalf("missing channel = %q", res.reply)
	}
}

func TestVerifyInteraction(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"type":1}`)
	now := time.Now()
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := hex.EncodeToString(ed25519.Sign(priv, append([]byte(ts), body...)))
	if !verifyInteraction(pub, sig, ts, body, now) {
		t.Fatal("valid signature rejected")
	}
	if verifyInteraction(pub, sig, ts, []byte(`{"type":2}`), now) {
		t.Fatal("tampered body accepted")
	}
	stale := strconv.FormatInt(now.Unix()-3600, 10)
	staleSig := hex.EncodeToString(ed25519.Sign(priv, append([]byte(stale), body...)))
	if verifyInteraction(pub, staleSig, stale, body, now) {
		t.Fatal("stale timestamp accepted")
	}
	if verifyInteraction(pub, "zzzz", ts, body, now) {
		t.Fatal("garbage signature accepted")
	}
}

func TestInteractionsEndpointPingAndGuildRefusal(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c.cfg.publicKeyHex = hex.EncodeToString(pub)
	post := func(payload string) *httptest.ResponseRecorder {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		req := httptest.NewRequest("POST", "/interactions", strings.NewReader(payload))
		req.Header.Set("X-Signature-Timestamp", ts)
		req.Header.Set("X-Signature-Ed25519",
			hex.EncodeToString(ed25519.Sign(priv, append([]byte(ts), payload...))))
		rec := httptest.NewRecorder()
		c.handleInteractions(rec, req)
		return rec
	}
	if rec := post(`{"type":1}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"type":1`) {
		t.Fatalf("ping = %d %s", rec.Code, rec.Body)
	}
	// unsigned -> 401
	req := httptest.NewRequest("POST", "/interactions", strings.NewReader(`{"type":1}`))
	rec := httptest.NewRecorder()
	c.handleInteractions(rec, req)
	if rec.Code != 401 {
		t.Fatalf("unsigned = %d, want 401", rec.Code)
	}
	// cult guild command -> refused ephemeral
	rec = post(`{"type":2,"guild_id":"418977829053661196","token":"x","member":{"roles":[],"user":{"id":"owner1","username":"oz"}},"data":{"name":"tacitus","options":[{"name":"status","type":1}]}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "not for this server") {
		t.Fatalf("cult refusal = %d %s", rec.Code, rec.Body)
	}
	// no public key configured -> 503 fail closed
	c.cfg.publicKeyHex = ""
	if rec := post(`{"type":1}`); rec.Code != 503 {
		t.Fatalf("unconfigured = %d, want 503", rec.Code)
	}
}

func TestSlashToKeyword(t *testing.T) {
	var in interaction
	payload := `{"type":2,"data":{"name":"tacitus","options":[{"name":"lock","type":1,"options":[{"name":"channel","type":7,"value":"c-general"}]}]}}`
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatal(err)
	}
	input, _, err := slashToKeyword(in)
	if err != nil || input != "lock <#c-general>" {
		t.Fatalf("slashToKeyword = %q err=%v", input, err)
	}
	payload = `{"type":2,"data":{"name":"tacitus","options":[{"name":"hail-text","type":1,"options":[{"name":"template","type":3,"value":"yo {user} seems sus"}]}]}}`
	_ = json.Unmarshal([]byte(payload), &in)
	input, _, err = slashToKeyword(in)
	if err != nil || input != `hail text "yo {user} seems sus"` {
		t.Fatalf("hail-text = %q err=%v", input, err)
	}
	// generated defs cover every verb exactly once, except token
	// (private-thread only by design, phase 3).
	defs := slashCommandDefs()
	subs := defs[0]["options"].([]map[string]any)
	// phase 5: operator verbs nest under /tacitus ops (25-cap);
	// count leaves: top subs - 1 group + ops children.
	leaf := len(subs) - 1
	for _, s := range subs {
		if s["name"] == "ops" {
			leaf += len(s["options"].([]map[string]any))
		}
	}
	if leaf != len(verbTable)-1 {
		t.Fatalf("slash leaves %d != verbs-1 %d", leaf, len(verbTable)-1)
	}
}
