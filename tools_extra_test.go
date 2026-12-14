package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEndpointTableShape(t *testing.T) {
	s, rec := newRecordingService(t, nil)
	tools := s.extraTools()
	if got := len(s.tools()); got != 141 {
		t.Fatalf("total tools = %d, want 141", got)
	}
	// every table row registered, tiers consistent, no duplicates
	seen := map[string]bool{}
	for _, ep := range endpoints {
		if seen[ep.name] {
			t.Fatalf("duplicate endpoint %s", ep.name)
		}
		seen[ep.name] = true
		if tools[ep.name] == nil {
			t.Fatalf("endpoint %s not registered", ep.name)
		}
		if ep.tier == tierRead && !extraReadTools[ep.name] {
			t.Fatalf("%s read tier missing from extraReadTools", ep.name)
		}
		if ep.tier == tierDestructive && !extraDestructiveTools[ep.name] {
			t.Fatalf("%s destructive tier missing from extraDestructiveTools", ep.name)
		}
		if ep.tier != tierRead && extraReadTools[ep.name] {
			t.Fatalf("%s mutating but in read set (would skip audit)", ep.name)
		}
	}
	// spot-check call shapes per group
	cases := []struct {
		tool, method, path string
		args               args
	}{
		{"guild_preview", "GET", "/guilds/111111111/preview", args{"guild_id": "111111111"}},
		{"prune_count", "GET", "/guilds/111111111/prune?days=7", args{"guild_id": "111111111", "days": float64(7)}},
		{"reaction_add", "PUT", "/channels/222222222/messages/333333333/reactions/%F0%9F%94%A5/@me", args{"channel_id": "222222222", "message_id": "333333333", "emoji": "🔥"}},
		{"threads_active_list", "GET", "/guilds/111111111/threads/active", args{"guild_id": "111111111"}},
		{"typing", "POST", "/channels/222222222/typing", args{"channel_id": "222222222"}},
		{"automod_rules_list", "GET", "/guilds/111111111/auto-moderation/rules", args{"guild_id": "111111111"}},
		{"invite_get", "GET", "/invites/abc123?with_counts=true", args{"invite_code": "abc123", "with_counts": true}},
		{"leave_guild", "DELETE", "/users/@me/guilds/111111111", args{"guild_id": "111111111"}},
		{"command_guild_create", "POST", "/applications/444444444/guilds/111111111/commands", args{"application_id": "444444444", "guild_id": "111111111", "name": "x", "description": "y"}},
	}
	for _, tc := range cases {
		rec.calls = nil
		if _, _, err := tools[tc.tool](context.Background(), tc.args); err != nil {
			t.Errorf("%s: %v", tc.tool, err)
			continue
		}
		got := rec.calls[0]
		if got.method != tc.method || got.path != tc.path {
			t.Errorf("%s call = %s %s, want %s %s", tc.tool, got.method, got.path, tc.method, tc.path)
		}
	}
	// bad snowflake rejected before any call
	rec.calls = nil
	if _, _, err := tools["guild_preview"](context.Background(), args{"guild_id": "nope"}); err == nil {
		t.Error("bad guild_id accepted")
	}
	if len(rec.calls) != 0 {
		t.Error("call made despite bad id")
	}
}

func TestBulkDeleteCaps(t *testing.T) {
	s, _ := newRecordingService(t, nil)
	for _, ids := range [][]any{
		{"111111111"},
		make([]any, 101),
		{"111111111", "not-an-id"},
	} {
		for i := range ids {
			if ids[i] == nil {
				ids[i] = fmt.Sprintf("1111111%02d", i)
			}
		}
		if _, _, err := s.bulkDelete(context.Background(),
			args{"channel_id": "222222222", "message_ids": ids}); err == nil {
			t.Errorf("bulk_delete accepted %d ids", len(ids))
		}
	}
	if !extraDestructiveTools["bulk_delete"] {
		t.Error("bulk_delete not in destructive set")
	}
}

func TestWebhookTokenRedactionAndStore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DISCORD_ADMIN_WEBHOOK_STORE", filepath.Join(dir, "tokens.json"))
	s, rec := newRecordingService(t, func(method, path string, body map[string]any) (string, int) {
		return `{"id":"555555555","token":"SECRETTOKEN","name":"hook"}`, 200
	})
	out, _, err := s.webhookCreate(context.Background(),
		args{"channel_id": "222222222", "name": "hook"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%v", string(out.(json.RawMessage))), "SECRETTOKEN") {
		t.Fatal("webhook token returned to caller")
	}
	info, err := os.Stat(filepath.Join(dir, "tokens.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("store mode = %v err=%v", info.Mode(), err)
	}
	// execute uses stored token in path, tags content, redacts response
	rec.respond = func(method, path string, body map[string]any) (string, int) {
		if !strings.Contains(path, "/webhooks/555555555/SECRETTOKEN") {
			t.Errorf("execute path missing stored token: %s", path)
		}
		return `{"id":"666666666","token":"SECRETTOKEN"}`, 200
	}
	out, _, err = s.webhookExecute(context.Background(),
		args{"webhook_id": "555555555", "content": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out.(json.RawMessage)), "SECRETTOKEN") {
		t.Fatal("execute response leaked token")
	}
	body := rec.calls[len(rec.calls)-1].body
	if body["content"] != "hello" {
		t.Fatalf("content = %v", body["content"])
	}
	// unknown webhook errors plainly, no call
	before := len(rec.calls)
	if _, _, err := s.webhookExecute(context.Background(),
		args{"webhook_id": "999999999", "content": "x"}); err == nil {
		t.Fatal("unknown webhook execute accepted")
	}
	if len(rec.calls) != before {
		t.Fatal("call made for unknown webhook")
	}
	// list-style redaction nested
	redacted := redactSecrets(json.RawMessage(`[{"id":"1","token":"SECRETTOKEN"}]`))
	if strings.Contains(string(redacted), "SECRETTOKEN") {
		t.Fatal("nested token not redacted")
	}
}

func TestAttachmentMultipart(t *testing.T) {
	var gotFilename, gotPayload string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("multipart parse: %v", err)
		}
		gotPayload = r.FormValue("payload_json")
		_, hdr, err := r.FormFile("files[0]")
		if err != nil {
			t.Errorf("file part: %v", err)
		} else {
			gotFilename = hdr.Filename
		}
		fmt.Fprint(w, `{"id":"777777777"}`)
	}))
	defer srv.Close()
	d := &discordClient{base: srv.URL, token: "faketoken", http: srv.Client()}
	s := &service{discord: d}
	_, _, err := s.messageSendAttachment(context.Background(), args{
		"channel_id":  "222222222",
		"content":     "look",
		"filename":    "../../etc/evil name.png",
		"file_base64": base64.StdEncoding.EncodeToString([]byte("png-ish bytes")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotFilename != "evil_name.png" {
		t.Fatalf("filename = %q, want sanitized", gotFilename)
	}
	if !strings.Contains(gotPayload, `"look"`) || strings.Contains(gotPayload, "-- tacitus") {
		t.Fatalf("payload = %s", gotPayload)
	}
	// oversize rejected
	big := base64.StdEncoding.EncodeToString(make([]byte, maxAttachmentBytes+1))
	if _, _, err := s.messageSendAttachment(context.Background(), args{
		"channel_id": "222222222", "filename": "x.bin", "file_base64": big,
	}); err == nil {
		t.Fatal("oversize attachment accepted")
	}
}

func TestDmSendNoTagAndEmojiCreate(t *testing.T) {
	s, rec := newRecordingService(t, nil)
	if _, _, err := s.dmSend(context.Background(),
		args{"channel_id": "222222222", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	body := rec.calls[0].body
	if body["content"] != "hi" {
		t.Fatalf("dm content = %v", body["content"])
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	if _, _, err := s.emojiCreate(context.Background(), args{
		"guild_id": "111111111", "name": "glitch",
		"image_base64": base64.StdEncoding.EncodeToString(png),
	}); err != nil {
		t.Fatal(err)
	}
	emojiBody := rec.calls[1].body
	if !strings.HasPrefix(emojiBody["image"].(string), "data:image/png;base64,") {
		t.Fatalf("emoji image = %.40v", emojiBody["image"])
	}
}
