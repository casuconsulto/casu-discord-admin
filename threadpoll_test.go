package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripBotMention(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<@" + defaultAppID + "> help", "help"},
		{"<@!" + defaultAppID + "> cooldown list", "cooldown list"},
		{"@tacitus help", "help"},
		{"@Tacitus: status", "status"},
		{"@tacitus, help", "help"},
		{"<@" + defaultAppID + ">", ""},
		{"help", "help"},
		{"@tacitusbot help", "@tacitusbot help"},   // not our mention
		{"<@123456789> help", "<@123456789> help"}, // someone else
		{"say @tacitus help", "say @tacitus help"}, // not leading
	}
	for _, tc := range cases {
		if got := stripBotMention(tc.in, defaultAppID); got != tc.want {
			t.Errorf("stripBotMention(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExecuteMentionWorkaround(t *testing.T) {
	var calls []string
	c := testCore(t, &calls)
	ctx := context.Background()
	for _, in := range []string{
		"<@" + defaultAppID + "> help",
		"@tacitus help",
	} {
		res := c.execute(ctx, ownerInv, in, false)
		if strings.Contains(res.reply, "unknown verb") || res.reply == "" {
			t.Fatalf("execute(%q) reply = %q", in, res.reply)
		}
		if !strings.Contains(res.reply, "verb") {
			t.Fatalf("execute(%q) should be help, got %q", in, res.reply)
		}
	}
}

// empty-content human messages (MESSAGE_CONTENT intent off) must get
// a diagnostic reply + audit, never silent seen; the diagnostic is
// rate-limited per thread but the audit records every one.
func TestPollEmptyContentDiagnoses(t *testing.T) {
	var posts []string
	mux := http.NewServeMux()
	mux.HandleFunc("/channels/t1/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			posts = append(posts, string(buf[:n]))
			fmt.Fprint(w, `{"id":"999"}`)
			return
		}
		id := "100"
		if strings.Contains(r.URL.RawQuery, "after=100") {
			id = "101"
		}
		fmt.Fprintf(w, `[{"id":%q,"type":0,"content":"",
			"author":{"id":"owner1","username":"oz","bot":false},
			"member":{"roles":[]}}]`, id)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	audit, err := openAudit(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	svc := &service{discord: newDiscordClient(srv.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	c := newControlCore(svc, cfg)
	c.state.Threads["owner1"] = &threadReg{
		ThreadID: "t1", Cursor: "0", Seen: map[string]bool{}}

	ctx := context.Background()
	if _, err := c.pollThreadsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 || !strings.Contains(posts[0], "Message Content Intent") ||
		!strings.Contains(posts[0], "@tacitus help") {
		t.Fatalf("first empty message posts = %v", posts)
	}
	// second empty message inside the cooldown: no second diagnostic,
	// but still audited (never silent).
	if _, err := c.pollThreadsOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(posts) != 1 {
		t.Fatalf("diagnostic not rate-limited: %v", posts)
	}
	b, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "empty-content"); n != 2 {
		t.Fatalf("audit empty-content entries = %d, want 2:\n%s", n, b)
	}
	if c.state.Threads["owner1"].Cursor != "101" {
		t.Fatalf("cursor = %q, want 101", c.state.Threads["owner1"].Cursor)
	}
}
