package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// minimal discord rest client (api v10), stdlib only. rest-only by
// design: no gateway, no intents, no presence. see SPEC.md.
type discordClient struct {
	base  string
	token string
	http  *http.Client
	sleep func(time.Duration) // injectable for tests
}

func newDiscordClient(base, token string) *discordClient {
	if base == "" {
		base = "https://discord.com/api/v10"
	}
	return &discordClient{
		base:  base,
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
		sleep: time.Sleep,
	}
}

type apiError struct {
	Status int
	Msg    string
}

func (e *apiError) Error() string { return fmt.Sprintf("discord %d: %s", e.Status, e.Msg) }

// do performs one discord api call, honoring 429 retry_after with
// bounded retries. reason, when set, rides x-audit-log-reason so
// discord's own audit log says why.
func (c *discordClient) do(ctx context.Context, method, path string, body any, reason string) (json.RawMessage, int, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, 0, &apiError{400, "unmarshalable body"}
		}
	}
	for attempt := 0; attempt < 4; attempt++ {
		var reader io.Reader
		if payload != nil {
			reader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
		if err != nil {
			return nil, 0, &apiError{400, err.Error()}
		}
		req.Header.Set("authorization", "Bot "+c.token)
		req.Header.Set("user-agent", "DiscordBot (https://github.com/ozmos343/casu-discord-admin, 0.1.0)")
		req.Header.Set("accept", "application/json")
		if payload != nil {
			req.Header.Set("content-type", "application/json")
		}
		if reason != "" {
			req.Header.Set("x-audit-log-reason", url.QueryEscape(reason))
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, 0, &apiError{502, "discord unreachable: " + err.Error()}
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == 429 && attempt < 3 {
			var rl struct {
				RetryAfter float64 `json:"retry_after"`
			}
			json.Unmarshal(raw, &rl)
			wait := time.Duration(rl.RetryAfter * float64(time.Second))
			if wait <= 0 {
				wait = time.Second
			}
			if wait > 30*time.Second {
				wait = 30 * time.Second
			}
			c.sleep(wait)
			continue
		}
		if resp.StatusCode >= 400 {
			msg := string(raw)
			if len(msg) > 500 {
				msg = msg[:500]
			}
			return nil, resp.StatusCode, &apiError{resp.StatusCode, msg}
		}
		if len(raw) == 0 {
			return json.RawMessage("null"), resp.StatusCode, nil
		}
		return json.RawMessage(raw), resp.StatusCode, nil
	}
	return nil, 429, &apiError{429, "rate limited after retries"}
}
