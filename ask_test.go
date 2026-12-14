package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fake bidipoqo: captures submits, serves scripted chain status.
type fakeBidipoqo struct {
	mu       sync.Mutex
	submits  []map[string]any
	authSeen []string
	status   string // json body for /status
	nextID   int
}

func (f *fakeBidipoqo) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/bidipoqo/submit-machine", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.submits = append(f.submits, body)
		f.authSeen = append(f.authSeen, r.Header.Get("authorization"))
		f.nextID++
		id := fmt.Sprintf("bp-20261214-130000-%06d", f.nextID)
		f.mu.Unlock()
		fmt.Fprintf(w, `{"ok":true,"id":%q}`, id)
	})
	mux.HandleFunc("/api/bidipoqo/status", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		fmt.Fprint(w, f.status)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// fake discord for ask tests: gate fixtures + message capture +
// private-thread creation.
type fakeAskDiscord struct {
	mu       sync.Mutex
	messages []struct{ Channel, Content string }
}

func (f *fakeAskDiscord) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/roles", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"id":"`+defaultControlGuildID+`","name":"@everyone","position":0,"color":0},
			{"id":"r-member","name":"member","position":1,"color":0},
			{"id":"r-tacitus","name":"tacitus","position":2,"color":0,"managed":true}]`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"`+defaultControlGuildID+`","owner_id":"owner1"}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/members/"+defaultAppID, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"roles":["r-tacitus"]}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if r.Method == "POST" && len(parts) == 3 && parts[0] == "channels" && parts[2] == "messages" {
			f.mu.Lock()
			f.messages = append(f.messages, struct{ Channel, Content string }{
				parts[1], fmt.Sprint(body["content"])})
			f.mu.Unlock()
			fmt.Fprint(w, `{"id":"m1"}`)
			return
		}
		if r.Method == "POST" && len(parts) == 3 && parts[2] == "threads" {
			fmt.Fprint(w, `{"id":"t-config"}`)
			return
		}
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func askTestCore(t *testing.T) (*controlCore, *fakeBidipoqo, *fakeAskDiscord) {
	t.Helper()
	bp := &fakeBidipoqo{status: `{"ok":true,"chain_state":"working","answer":null}`}
	bpSrv := bp.server(t)
	dc := &fakeAskDiscord{}
	dcSrv := dc.server(t)
	audit, _ := openAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	svc := &service{discord: newDiscordClient(dcSrv.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	cfg.controlSecret = ""
	cfg.bidipoqoURL = bpSrv.URL
	cfg.bidipoqoToken = "machine-token-test"
	return newControlCore(svc, cfg), bp, dc
}

func TestParseAskText(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"ask tacitus what is up?", "what is up?", true},
		{`ASK TACITUS "quoted, verbatim!"`, "quoted, verbatim!", true},
		{"ask tacitus  keep  inner   spacing", "keep  inner   spacing", true},
		{"ask tacitus", "", false},
		{"ask what is up", "", false},
		{"asktacitus hi", "", false},
	}
	for _, tc := range cases {
		got, ok := parseAskText(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseAskText(%q) = %q,%v want %q,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSlashAskVerbatim(t *testing.T) {
	var in interaction
	payload := `{"type":2,"data":{"name":"tacitus","options":[{"name":"ask","type":1,"options":[{"name":"text","type":3,"value":"why is \"x\" > y?"}]}]}}`
	if err := json.Unmarshal([]byte(payload), &in); err != nil {
		t.Fatal(err)
	}
	input, _, err := slashToKeyword(in)
	if err != nil || input != `ask tacitus why is "x" > y?` {
		t.Fatalf("slash ask = %q err=%v", input, err)
	}
	// ask is in the generated slash defs
	found := false
	for _, sub := range slashCommandDefs()[0]["options"].([]map[string]any) {
		if sub["name"] == "ask" {
			found = true
		}
	}
	if !found {
		t.Fatal("ask subcommand missing from generated defs")
	}
}

func TestAskGateSubmitAndOneOpen(t *testing.T) {
	c, bp, _ := askTestCore(t)
	ctx := context.Background()

	// non-gated member: refused, nothing submitted.
	res := c.execute(ctx, invoker{userID: "u2", username: "mem", roleIDs: []string{"r-member"},
		surface: "thread", channelID: "t1"}, "ask tacitus hello?", false)
	if !strings.Contains(res.reply, "not for you") {
		t.Fatalf("member ask reply = %q", res.reply)
	}
	if len(bp.submits) != 0 {
		t.Fatal("denied ask still submitted")
	}

	// owner ask: ack names job + slow lane; framing carries boundary.
	res = c.execute(ctx, ownerInv, "ask tacitus is the bot-log feed on?", false)
	if !strings.Contains(res.reply, "sent to tacitus, job bp-20261214-130000-000001") ||
		!strings.Contains(res.reply, "slow lane") {
		t.Fatalf("ack = %q", res.reply)
	}
	if len(bp.submits) != 1 {
		t.Fatalf("submits = %d", len(bp.submits))
	}
	sub := bp.submits[0]
	if sub["origin"] != "discord-control" {
		t.Fatalf("origin = %v", sub["origin"])
	}
	chain, _ := sub["chain"].(map[string]any)
	if chain["turn_cap"] != float64(askTurnCap) || chain["deadline_seconds"] != float64(askDeadlineSecs) {
		t.Fatalf("chain policy = %v", chain)
	}
	framed, _ := sub["text"].(string)
	for _, want := range []string{"origin: discord-control", "casuconsulto.click",
		defaultControlGuildID, "oz (owner1)", "no recovery, health, or private material",
		"ask verbatim:\nis the bot-log feed on?"} {
		if !strings.Contains(framed, want) {
			t.Fatalf("framing missing %q:\n%s", want, framed)
		}
	}
	if bp.authSeen[0] != "Bearer machine-token-test" {
		t.Fatalf("auth header = %q", bp.authSeen[0])
	}

	// second ask while one is open: refused, no new submit.
	res = c.execute(ctx, ownerInv, "ask tacitus another one", false)
	if !strings.Contains(res.reply, "already have an open ask") ||
		!strings.Contains(res.reply, "bp-20261214-130000-000001") {
		t.Fatalf("one-open refusal = %q", res.reply)
	}
	if len(bp.submits) != 1 {
		t.Fatal("second ask submitted despite open ask")
	}

	// over-length and empty asks refuse before submit (fresh user so
	// the one-open check is not what fires).
	other := invoker{userID: "owner1", username: "oz", surface: "thread", channelID: "t1"}
	_ = other
	c2, bp2, _ := askTestCore(t)
	res = c2.execute(ctx, ownerInv, "ask tacitus "+strings.Repeat("x", askMaxChars+1), false)
	if !strings.Contains(res.reply, "too long") || len(bp2.submits) != 0 {
		t.Fatalf("over-length = %q submits=%d", res.reply, len(bp2.submits))
	}
	res = c2.execute(ctx, ownerInv, "ask tacitus", false)
	if !strings.Contains(res.reply, "usage:") || len(bp2.submits) != 0 {
		t.Fatalf("empty ask = %q submits=%d", res.reply, len(bp2.submits))
	}
	// unconfigured lane refuses cleanly.
	c2.cfg.bidipoqoToken = ""
	res = c2.execute(ctx, ownerInv, "ask tacitus hello?", false)
	if !strings.Contains(res.reply, "not configured") {
		t.Fatalf("unconfigured = %q", res.reply)
	}
}

func TestAskPollDoneNeedsFailed(t *testing.T) {
	c, bp, dc := askTestCore(t)
	ctx := context.Background()
	res := c.execute(ctx, ownerInv, "ask tacitus status?", false)
	if !strings.Contains(res.reply, "job bp-") {
		t.Fatalf("ack = %q", res.reply)
	}

	// needs: surfaced once as a question, ask stays open.
	bp.mu.Lock()
	bp.status = `{"ok":true,"chain_state":"waiting-on-needs","needs":{"summary":"send a message in main chat"},"answer":null}`
	bp.mu.Unlock()
	c.pollAsksOnce(ctx)
	c.pollAsksOnce(ctx)
	needsMsgs := 0
	for _, m := range dc.messages {
		if strings.Contains(m.Content, "needs something") {
			needsMsgs++
			if m.Channel != "t1" || !strings.Contains(m.Content, "send a message in main chat") {
				t.Fatalf("needs message = %+v", m)
			}
		}
	}
	if needsMsgs != 1 {
		t.Fatalf("needs surfaced %d times, want 1", needsMsgs)
	}
	if c.openAskCount() != 1 {
		t.Fatal("ask closed while waiting on needs")
	}

	// done: labeled reply in the thread, ask closes, re-ask allowed.
	bp.mu.Lock()
	bp.status = `{"ok":true,"chain_state":"done","answer":"all feeds on."}`
	bp.mu.Unlock()
	c.pollAsksOnce(ctx)
	last := dc.messages[len(dc.messages)-1]
	if last.Channel != "t1" || !strings.HasPrefix(last.Content, askReplyLabel) ||
		!strings.Contains(last.Content, "bp-20261214-130000-000001") ||
		!strings.Contains(last.Content, "all feeds on.") {
		t.Fatalf("reply = %+v", last)
	}
	if c.openAskCount() != 0 {
		t.Fatal("ask still open after done")
	}
	// polling again does not repost (dedupe via done state).
	before := len(dc.messages)
	c.pollAsksOnce(ctx)
	if len(dc.messages) != before {
		t.Fatal("reply reposted on later poll")
	}
	res = c.execute(ctx, ownerInv, "ask tacitus again?", false)
	if !strings.Contains(res.reply, "sent to tacitus") {
		t.Fatalf("re-ask after done = %q", res.reply)
	}

	// failed chain: labeled failure, ask closes.
	bp.mu.Lock()
	bp.status = `{"ok":true,"chain_state":"failed","error":"chain deadline exceeded"}`
	bp.mu.Unlock()
	c.pollAsksOnce(ctx)
	last = dc.messages[len(dc.messages)-1]
	if !strings.HasPrefix(last.Content, askReplyLabel) ||
		!strings.Contains(last.Content, "failed") ||
		!strings.Contains(last.Content, "chain deadline exceeded") {
		t.Fatalf("failure reply = %+v", last)
	}
	if c.openAskCount() != 0 {
		t.Fatal("ask still open after failure")
	}
}

func TestAskSlashDestinationIsConfigThread(t *testing.T) {
	c, _, dc := askTestCore(t)
	ctx := context.Background()
	slashInv := invoker{userID: "owner1", username: "oz", surface: "slash", channelID: "c-public"}
	res := c.execute(ctx, slashInv, "ask tacitus hello from slash", false)
	if !strings.Contains(res.reply, "sent to tacitus, job bp-") ||
		!strings.Contains(res.reply, "<#t-config>") {
		t.Fatalf("slash ack = %q", res.reply)
	}
	c.mu.Lock()
	var dest string
	for _, rec := range c.state.Asks {
		dest = rec.DestChannelID
	}
	c.mu.Unlock()
	if dest != "t-config" {
		t.Fatalf("slash reply dest = %q, want config thread (not invoking channel)", dest)
	}
	_ = dc
}

func TestChunkReply(t *testing.T) {
	answer := strings.Repeat("line of answer text here\n", 200) // ~5200 chars
	chunks := chunkReply("bp-1", answer)
	if len(chunks) < 3 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	if !strings.HasPrefix(chunks[0], askReplyLabel+" (job bp-1)") {
		t.Fatalf("first chunk header = %q", chunks[0][:60])
	}
	for i, ch := range chunks {
		if len([]rune(ch)) > 2000 {
			t.Fatalf("chunk %d too long: %d", i, len([]rune(ch)))
		}
		if i > 0 && !strings.HasPrefix(ch, "(continued)") {
			t.Fatalf("chunk %d missing continuation mark", i)
		}
	}
	joined := strings.Join(chunks, "")
	if !strings.Contains(joined, "line of answer text here") {
		t.Fatal("answer content lost in chunking")
	}
}
