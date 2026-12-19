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
	"strings"
	"testing"
)

// any-channel commands (oz dec 19): bare valid grammar executes,
// chatter silent, non-gated silent public, private verbs refused,
// mention form works, confirm same-channel.
func channelCore(t *testing.T, posts *[]string, auditPath string) *controlCore {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/roles", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"id":"`+defaultControlGuildID+`","name":"@everyone","position":0,"color":0},
			{"id":"r-admin","name":"admin","position":1,"color":0},
			{"id":"r-member","name":"member","position":1,"color":0},
			{"id":"r-tacitus","name":"tacitus","position":2,"color":0,"managed":true}]`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"`+defaultControlGuildID+`","owner_id":"owner1"}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/members/"+defaultAppID, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"roles":["r-tacitus"]}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/channels", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
			{"id":"c-general","name":"general","type":0,"permission_overwrites":[]},
			{"id":"c-gitlog","name":"git-log","type":15,"topic":"feed","permission_overwrites":[
				{"id":"`+defaultControlGuildID+`","type":0,"allow":"0","deny":"377957124096"}]}]`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages") {
			var payload struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal(body, &payload)
			*posts = append(*posts, r.URL.Path+" :: "+payload.Content)
		}
		fmt.Fprint(w, `{}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	audit, _ := openAudit(auditPath)
	svc := &service{discord: newDiscordClient(srv.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	cfg.controlSecret = ""
	return newControlCore(svc, cfg)
}

var msgSeq int

func chanMsg(authorID, content string, roles ...string) gatewayMessage {
	msgSeq++
	var m gatewayMessage
	m.ID = fmt.Sprint(9000 + msgSeq)
	m.Type = 0
	m.Content = content
	m.GuildID = defaultControlGuildID
	m.ChannelID = "c-general"
	m.Author.ID = authorID
	m.Author.Username = authorID
	m.Member = &struct {
		Roles []string `json:"roles"`
	}{Roles: roles}
	return m
}

func TestChannelBareValidExecutes(t *testing.T) {
	var posts []string
	c := channelCore(t, &posts, filepath.Join(t.TempDir(), "audit.jsonl"))
	ctx := context.Background()
	c.processChannelMessage(ctx, chanMsg("owner1", "lock #general"))
	if len(posts) != 1 || !strings.Contains(posts[0], "locked #general") ||
		!strings.HasPrefix(posts[0], "/channels/c-general/messages") {
		t.Fatalf("bare lock posts = %v", posts)
	}
	// cooldown list bare (oz proof shape)
	c.processChannelMessage(ctx, chanMsg("owner1", "cooldown list"))
	if len(posts) != 2 {
		t.Fatalf("cooldown list should reply (seam error ok): %v", posts)
	}
}

func TestChannelChatterSilent(t *testing.T) {
	var posts []string
	c := channelCore(t, &posts, filepath.Join(t.TempDir(), "audit.jsonl"))
	ctx := context.Background()
	for _, s := range []string{
		"status of the build?",
		"help me with this",
		"lock the door when you leave",
		"confirm",
		"chat about the weather today",
		"model trains are neat",
		"unknownverb stuff",
		"status\nsecond line",
	} {
		c.processChannelMessage(ctx, chanMsg("owner1", s))
	}
	if len(posts) != 0 {
		t.Fatalf("chatter produced replies: %v", posts)
	}
}

func TestChannelNonGatedSilentPublic(t *testing.T) {
	var posts []string
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	c := channelCore(t, &posts, auditPath)
	ctx := context.Background()
	c.processChannelMessage(ctx, chanMsg("u2", "lock #general", "r-member"))
	c.processChannelMessage(ctx, chanMsg("u2", "<@"+defaultAppID+"> status", "r-member"))
	if len(posts) != 0 {
		t.Fatalf("non-gated got public reply: %v", posts)
	}
	b, _ := os.ReadFile(auditPath)
	if n := strings.Count(string(b), "public-denied"); n != 1 {
		t.Fatalf("denial audit throttled to 1, got %d: %s", n, b)
	}
}

func TestChannelPrivateVerbsRefused(t *testing.T) {
	var posts []string
	c := channelCore(t, &posts, filepath.Join(t.TempDir(), "audit.jsonl"))
	ctx := context.Background()
	c.processChannelMessage(ctx, chanMsg("owner1", "<@"+defaultAppID+"> chat hello there"))
	c.processChannelMessage(ctx, chanMsg("owner1", "model"))
	c.processChannelMessage(ctx, chanMsg("owner1", "ask tacitus what is up"))
	if len(posts) != 3 {
		t.Fatalf("private refusals = %v", posts)
	}
	for _, p := range posts {
		if !strings.Contains(p, "config-thread only") {
			t.Fatalf("refusal wording: %q", p)
		}
	}
}

func TestChannelMentionFormAndUsage(t *testing.T) {
	var posts []string
	c := channelCore(t, &posts, filepath.Join(t.TempDir(), "audit.jsonl"))
	ctx := context.Background()
	c.processChannelMessage(ctx, chanMsg("owner1", "<@"+defaultAppID+"> status"))
	if len(posts) != 1 || !strings.Contains(posts[0], "gateway") {
		t.Fatalf("mention status = %v", posts)
	}
	c.processChannelMessage(ctx, chanMsg("owner1", "@tacitus lock"))
	if len(posts) != 2 || !strings.Contains(posts[1], "usage:") {
		t.Fatalf("mention usage = %v", posts)
	}
	c.processChannelMessage(ctx, chanMsg("owner1", "@tacitus frobnicate"))
	if len(posts) != 3 || !strings.Contains(posts[2], "unknown verb") {
		t.Fatalf("mention unknown = %v", posts)
	}
}

func TestChannelConfirmSameChannel(t *testing.T) {
	var posts []string
	c := channelCore(t, &posts, filepath.Join(t.TempDir(), "audit.jsonl"))
	ctx := context.Background()
	c.processChannelMessage(ctx, chanMsg("owner1", "unlock #git-log"))
	if len(posts) != 1 || !strings.Contains(posts[0], "pending") {
		t.Fatalf("unlock should pend: %v", posts)
	}
	// confirm in a different channel: chatter, no execution
	other := chanMsg("owner1", "confirm")
	other.ChannelID = "c-other"
	c.processChannelMessage(ctx, other)
	if len(posts) != 1 {
		t.Fatalf("cross-channel confirm acted: %v", posts)
	}
	// same channel confirm executes
	c.processChannelMessage(ctx, chanMsg("owner1", "confirm"))
	if len(posts) != 2 || !strings.Contains(posts[1], "unlocked #git-log") {
		t.Fatalf("same-channel confirm = %v", posts)
	}
}

func TestParsePublicGrammarTable(t *testing.T) {
	c := &controlCore{cfg: loadControlConfig()}
	valid := []string{"status", "help", "help cooldown", "cooldown list",
		"cooldown revoke Ghosty", "lock #general", "slowmode #general 10",
		"feed blog on", "hail off", "np", ":np.link", "excuse",
		"mu ai #general on", "votes <@123>", "acl", "config"}
	for _, s := range valid {
		if p := c.parsePublicCommand(s); !p.ok {
			t.Errorf("%q should parse valid, got %+v", s, p)
		}
	}
	invalid := []string{"status please", "lock", "lock the door",
		"slowmode #general soon", "feed blog maybe", "hail maybe",
		"cooldown frobnicate x", "votes", "mu ai #general maybe"}
	for _, s := range invalid {
		if p := c.parsePublicCommand(s); p.ok {
			t.Errorf("%q should not parse valid, got %+v", s, p)
		}
	}
}
