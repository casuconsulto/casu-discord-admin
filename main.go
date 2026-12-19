package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// casu-discord-admin: loopback-only admin service for oz's discord
// servers, behind casu-mcp. holds the bot token so nothing else has to.
// env: DISCORD_BOT_TOKEN, DISCORD_ADMIN_HMAC_SECRET (both required,
// mode-600 env file on the box), DISCORD_ADMIN_ADDR (default
// 127.0.0.1:8023), DISCORD_ADMIN_AUDIT_LOG (default state/audit.jsonl),
// DISCORD_ADMIN_WEBHOOK_STORE (default state/webhook-tokens.json,
// mode 600), DISCORD_API_BASE (tests only).
func main() {
	token := os.Getenv("DISCORD_BOT_TOKEN")
	secret := os.Getenv("DISCORD_ADMIN_HMAC_SECRET")
	if secret == "" {
		log.Fatal("DISCORD_ADMIN_HMAC_SECRET required")
	}
	if token == "" && os.Getenv("DISCORD_ADMIN_ALLOW_NO_TOKEN") != "1" {
		log.Fatal("DISCORD_BOT_TOKEN required (or DISCORD_ADMIN_ALLOW_NO_TOKEN=1 for local dev)")
	}
	addr := os.Getenv("DISCORD_ADMIN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8023"
	}
	if host, _, err := net.SplitHostPort(addr); err != nil ||
		(host != "127.0.0.1" && host != "localhost" && host != "::1") {
		log.Fatalf("DISCORD_ADMIN_ADDR must be loopback, got %q", addr)
	}
	auditPath := os.Getenv("DISCORD_ADMIN_AUDIT_LOG")
	if auditPath == "" {
		auditPath = "state/audit.jsonl"
	}
	audit, err := openAudit(auditPath)
	if err != nil {
		log.Fatalf("audit log: %v", err)
	}
	svc := &service{
		discord: newDiscordClient(os.Getenv("DISCORD_API_BASE"), token),
		audit:   audit,
		signer:  newSigner(secret),
	}
	control := newControlCore(svc, loadControlConfig())
	if token != "" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := control.registerSlashCommands(ctx); err != nil {
				log.Printf("control: slash registration failed: %v", err)
			} else {
				log.Printf("control: slash commands registered guild-scoped")
			}
		}()
		go control.threadPollLoop()
		control.startGateway()
		go control.askPollLoop()
		go control.reminderPollLoop()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		names := toolNames()
		sort.Strings(names)
		control.mu.Lock()
		sigFails, lastPoll, lastAskPoll := control.sigFails, control.lastPoll, control.lastAskPoll
		control.mu.Unlock()
		writeJSON(w, 200, map[string]any{
			"ok": true, "service": "casu-discord-admin",
			"token_configured": token != "", "tools": names,
			"control": map[string]any{
				"public_key_configured": control.cfg.publicKeyHex != "",
				"bad_signatures":        sigFails,
				"thread_poller_last":    lastPoll.Format(time.RFC3339),
				"ask_lane_configured":   control.bidipoqoConfigured(),
				"open_asks":             control.openAskCount(),
				"ask_poller_last":       lastAskPoll.Format(time.RFC3339),
				"chat_configured":       control.chatConfigured(),
				"chat_model":            control.currentModel(),
				"chat_model_default":    control.defaultModel(),
				"packs_cached_at":       control.packsCachedAt(),
				"token_sessions":        control.tokenSessionCount(),
				"clown_seam_configured": control.cfg.clownSeamSecret != "",
				"clown_seam_url":        control.cfg.clownSeamURL,
				"gateway":               control.gateway.snapshot(),
			},
		})
	})
	// the one public route (via caddy): signature-verified inside.
	mux.HandleFunc("POST /interactions", control.handleInteractions)
	// phase 5 event seam: deploy/test/gitlog/ransom outcomes (§7.2)
	mux.HandleFunc("POST /v1/event", control.handleEvent)
	mux.HandleFunc("POST /v1/tools/", func(w http.ResponseWriter, r *http.Request) {
		body, err := readBody(r)
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "unreadable body"})
			return
		}
		if !svc.signer.verify(r, body) {
			writeJSON(w, 401, map[string]any{"ok": false, "error": "bad signature"})
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/v1/tools/")
		result, status := svc.dispatch(r.Context(), name, body)
		writeJSON(w, status, result)
	})

	log.Printf("casu-discord-admin listening on %s (loopback, %d tools)",
		addr, len(toolNames()))
	log.Fatal(http.ListenAndServe(addr, mux))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
