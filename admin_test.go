package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInvitePermissions(t *testing.T) {
	// oz's explicit call: administrator (8). see SPEC.md.
	if got := invitePermissions(); got != 8 {
		t.Fatalf("invite permissions = %d, want 8 (administrator)", got)
	}
	if got := scopedAlternativePermissions(); got != 1497266253047 {
		t.Fatalf("scoped alternative = %d, want 1497266253047", got)
	}
	// every permission the gigglebitch structure grants must be held by
	// the bot, or discord 403s the role creation.
	raw, err := os.ReadFile("config/casuconsulto-server.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec structureSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if err := validateStructure(spec); err != nil {
		t.Fatalf("gigglebitch structure invalid: %v", err)
	}
	for _, r := range spec.Roles {
		v, err := permissionsValue(r.PermissionNames)
		if err != nil {
			t.Fatal(err)
		}
		if v&^scopedAlternativePermissions() != 0 {
			t.Fatalf("role %s grants %v the bot doesn't hold",
				r.Name, permissionNames(v&^scopedAlternativePermissions()))
		}
	}
}

func TestSignerAcceptRejectReplay(t *testing.T) {
	s := newSigner("test-secret")
	body := []byte(`{"guild_id":"123456789"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mk := func(sig string) *http.Request {
		r := httptest.NewRequest("POST", "/v1/tools/guild_get", nil)
		r.Header.Set("x-casu-timestamp", ts)
		r.Header.Set("x-casu-nonce", "nonce-1")
		r.Header.Set("x-casu-signature", sig)
		return r
	}
	good := s.sign(ts, "nonce-1", "POST", "/v1/tools/guild_get", body)
	if !s.verify(mk(good), body) {
		t.Fatal("valid signature rejected")
	}
	if s.verify(mk(good), body) {
		t.Fatal("replayed nonce accepted")
	}
	if s.verify(mk("deadbeef"), body) {
		t.Fatal("bad signature accepted")
	}
	stale := strconv.FormatInt(time.Now().Unix()-10000, 10)
	r := httptest.NewRequest("POST", "/v1/tools/guild_get", nil)
	r.Header.Set("x-casu-timestamp", stale)
	r.Header.Set("x-casu-nonce", "nonce-2")
	r.Header.Set("x-casu-signature", s.sign(stale, "nonce-2", "POST", "/v1/tools/guild_get", body))
	if s.verify(r, body) {
		t.Fatal("stale timestamp accepted")
	}
}

func TestAuditChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	a, err := openAudit(path)
	if err != nil {
		t.Fatal(err)
	}
	a.record("message_send", []byte(`{"content":"hi"}`), false, false, 200, true)
	a.record("member_ban", []byte(`{"user_id":"1"}`), true, true, 200, true)
	a.record("member_kick", []byte(`{}`), false, false, 400, false)
	n, ok := verifyAuditChain(path)
	if !ok || n != 3 {
		t.Fatalf("chain verify: n=%d ok=%v", n, ok)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "hi") && !strings.Contains(string(raw), "args_sha256") {
		t.Fatal("audit log stored raw args")
	}
	// reopening continues the chain
	a2, _ := openAudit(path)
	a2.record("message_send", []byte(`{}`), false, false, 200, true)
	if n, ok := verifyAuditChain(path); !ok || n != 4 {
		t.Fatalf("chain after reopen: n=%d ok=%v", n, ok)
	}
}

func TestPrepareMessageContentNoTag(t *testing.T) {
	// oz dec 14 2026: no signature tag; the tacitus account speaks in
	// its own voice. text passes through as written.
	cases := map[string]string{
		"hello":              "hello",
		"hello -- tacitus":   "hello -- tacitus",
		"hello -- tacitus  ": "hello -- tacitus",
		"":                   "",
	}
	for in, want := range cases {
		if got := prepareMessageContent(in); got != want {
			t.Fatalf("prepare(%q) = %q, want %q", in, got, want)
		}
	}
	long := prepareMessageContent(strings.Repeat("x", 5000))
	if len([]rune(long)) != 2000 || strings.Contains(long, "-- tacitus") {
		t.Fatalf("truncation broken: len=%d", len([]rune(long)))
	}
}

// fake discord: in-memory guild that structure apply can mutate.
type fakeDiscord struct {
	mu       sync.Mutex
	roles    []map[string]any
	channels []map[string]any
	nextID   int
	calls    []string
	rateOnce bool
}

func (f *fakeDiscord) id() string {
	f.nextID++
	return fmt.Sprintf("9000000000000000%02d", f.nextID)
}

func (f *fakeDiscord) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("authorization") != "Bot test-token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"message":"unauthorized"}`)
			return
		}
		if f.rateOnce && strings.Contains(r.URL.Path, "/messages") {
			f.rateOnce = false
			w.WriteHeader(429)
			fmt.Fprint(w, `{"retry_after":0.01,"global":false}`)
			return
		}
		var in map[string]any
		json.Unmarshal(body, &in)
		enc := func(v any) { json.NewEncoder(w).Encode(v) }
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/roles"):
			enc(f.roles)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/roles"):
			in["id"] = f.id()
			f.roles = append(f.roles, in)
			enc(in)
		case r.Method == "PATCH" && strings.Contains(r.URL.Path, "/roles/"):
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			for _, role := range f.roles {
				if role["id"] == id {
					for k, v := range in {
						role[k] = v
					}
					enc(role)
					return
				}
			}
			w.WriteHeader(404)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/channels"):
			enc(f.channels)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/channels"):
			in["id"] = f.id()
			if _, ok := in["permission_overwrites"]; !ok {
				in["permission_overwrites"] = []any{}
			}
			f.channels = append(f.channels, in)
			enc(in)
		case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/channels/"):
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			for _, ch := range f.channels {
				if ch["id"] == id {
					for k, v := range in {
						ch[k] = v
					}
					enc(ch)
					return
				}
			}
			w.WriteHeader(404)
		case r.Method == "PUT" && strings.Contains(r.URL.Path, "/permissions/"):
			parts := strings.Split(r.URL.Path, "/")
			chanID, targetID := parts[2], parts[4]
			for _, ch := range f.channels {
				if ch["id"] == chanID {
					ows, _ := ch["permission_overwrites"].([]any)
					replaced := false
					for i, ow := range ows {
						if ow.(map[string]any)["id"] == targetID {
							ows[i] = map[string]any{"id": targetID, "type": 0,
								"allow": in["allow"], "deny": in["deny"]}
							replaced = true
						}
					}
					if !replaced {
						ows = append(ows, map[string]any{"id": targetID, "type": 0,
							"allow": in["allow"], "deny": in["deny"]})
					}
					ch["permission_overwrites"] = ows
				}
			}
			w.WriteHeader(204)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages"):
			enc(map[string]any{"id": f.id(), "content": in["content"]})
		case r.Method == "DELETE" && strings.Contains(r.URL.Path, "/members/"):
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"not found in fake"}`)
		}
	})
}

func newTestService(t *testing.T, fake *fakeDiscord) (*service, func()) {
	t.Helper()
	srv := httptest.NewServer(fake.handler())
	audit, _ := openAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	svc := &service{
		discord: newDiscordClient(srv.URL, "test-token"),
		audit:   audit,
		signer:  newSigner("test-secret"),
	}
	svc.discord.sleep = func(time.Duration) {}
	return svc, srv.Close
}

func TestDestructiveGateAndAudit(t *testing.T) {
	fake := &fakeDiscord{}
	svc, done := newTestService(t, fake)
	defer done()
	ctx := context.Background()

	_, status := svc.dispatch(ctx, "member_kick",
		[]byte(`{"guild_id":"111111111","user_id":"222222222"}`))
	if status != 400 {
		t.Fatalf("kick without confirm/reason: status %d", status)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("gated kick reached discord: %v", fake.calls)
	}
	result, status := svc.dispatch(ctx, "member_kick",
		[]byte(`{"guild_id":"111111111","user_id":"222222222","confirm":true,"reason":"spam"}`))
	if status != 200 {
		t.Fatalf("confirmed kick: status %d result %v", status, result)
	}
	if n, ok := verifyAuditChain(svc.audit.path); !ok || n != 2 {
		t.Fatalf("audit rows for rejected+accepted kick: n=%d ok=%v", n, ok)
	}
}

func TestMessageSendNoTagAndRateLimit(t *testing.T) {
	fake := &fakeDiscord{rateOnce: true}
	svc, done := newTestService(t, fake)
	defer done()
	result, status := svc.dispatch(context.Background(), "message_send",
		[]byte(`{"channel_id":"333333333","content":"hello server"}`))
	if status != 200 {
		t.Fatalf("send after 429 retry: status %d %v", status, result)
	}
	data := result.(map[string]any)["data"].(map[string]any)
	if data["content"] != "hello server" {
		t.Fatalf("content altered: %v", data["content"])
	}
}

func TestStructureDryRunApplyIdempotent(t *testing.T) {
	guildID := "111111111111111111"
	everyonePerms, _ := permissionsValue([]string{"view_channel"})
	fake := &fakeDiscord{
		roles: []map[string]any{{
			"id": guildID, "name": "@everyone",
			"permissions": strconv.FormatUint(everyonePerms, 10),
			"color":       0, "hoist": false, "mentionable": false, "managed": false,
		}},
		channels: []map[string]any{{
			"id": "555555555", "name": "general", "type": 0,
			"permission_overwrites": []any{},
		}},
	}
	svc, done := newTestService(t, fake)
	defer done()
	ctx := context.Background()

	raw, err := os.ReadFile("config/casuconsulto-server.json")
	if err != nil {
		t.Fatal(err)
	}
	var specAny any
	json.Unmarshal(raw, &specAny)
	mkArgs := func(confirm bool) []byte {
		b, _ := json.Marshal(map[string]any{
			"guild_id": guildID, "structure": specAny, "confirm": confirm,
			"reason": "test apply",
		})
		return b
	}

	// dry-run: plan has creates + the general orphan, nothing mutates.
	result, status := svc.dispatch(ctx, "structure_diff", mkArgs(false))
	if status != 200 {
		t.Fatalf("diff status %d: %v", status, result)
	}
	data := result.(map[string]any)["data"].(map[string]any)
	counts := data["counts"].(map[string]int)
	if counts["create"] == 0 || counts["orphan"] != 1 {
		t.Fatalf("diff counts: %v", counts)
	}
	if len(fake.roles) != 1 || len(fake.channels) != 1 {
		t.Fatal("dry-run mutated the guild")
	}

	// apply without confirm is still a dry-run.
	result, _ = svc.dispatch(ctx, "apply_structure", mkArgs(false))
	data = result.(map[string]any)["data"].(map[string]any)
	if data["dry_run"] != true || len(fake.roles) != 1 {
		t.Fatal("unconfirmed apply mutated the guild")
	}

	// real apply, then re-apply must be all noop except the orphan.
	result, status = svc.dispatch(ctx, "apply_structure", mkArgs(true))
	if status != 200 {
		t.Fatalf("apply status %d: %v", status, result)
	}
	data = result.(map[string]any)["data"].(map[string]any)
	if data["dry_run"] != false {
		t.Fatal("confirmed apply reported dry_run")
	}
	result, status = svc.dispatch(ctx, "apply_structure", mkArgs(true))
	if status != 200 {
		t.Fatalf("re-apply status %d: %v", status, result)
	}
	data = result.(map[string]any)["data"].(map[string]any)
	counts = data["counts"].(map[string]int)
	if counts["create"] != 0 || counts["update"] != 0 {
		t.Fatalf("second apply not idempotent: %v plan=%v", counts, data["plan"])
	}
	if counts["orphan"] != 1 {
		t.Fatalf("orphan general should persist untouched: %v", counts)
	}
}

func TestUnknownToolAndBadSnowflake(t *testing.T) {
	fake := &fakeDiscord{}
	svc, done := newTestService(t, fake)
	defer done()
	if _, status := svc.dispatch(context.Background(), "guild_delete", []byte(`{}`)); status != 404 {
		t.Fatalf("guild_delete must not exist, status %d", status)
	}
	if _, status := svc.dispatch(context.Background(), "guild_get",
		[]byte(`{"guild_id":"../../etc"}`)); status != 400 {
		t.Fatalf("bad snowflake status %d", status)
	}
}
