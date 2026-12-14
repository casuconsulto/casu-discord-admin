package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// tool dispatch: POST /v1/tools/{name} with a json args object.
// reads are free (still hmac-signed); writes are audited; destructive
// writes additionally require confirm=true and a non-empty reason,
// enforced here in the service, not just described in the mcp layer.
// no guild delete, no ownership transfer. comprehensive surface in
// tools_extra.go; guild/self edit in guild_edit.go.

type args map[string]any

func (a args) str(key string) string {
	if v, ok := a[key].(string); ok {
		return v
	}
	return ""
}

func (a args) boolean(key string) bool {
	v, _ := a[key].(bool)
	return v
}

func (a args) num(key string, def int) int {
	if v, ok := a[key].(float64); ok {
		return int(v)
	}
	return def
}

func (a args) has(key string) bool {
	_, ok := a[key]
	return ok
}

// pick copies whitelisted keys through to a discord request body.
func (a args) pick(keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := a[k]; ok {
			out[k] = v
		}
	}
	return out
}

var snowflakeRe = regexp.MustCompile(`^[0-9]{5,25}$`)
var inviteCodeRe = regexp.MustCompile(`^[A-Za-z0-9-]{2,64}$`)

func (a args) id(key string) (string, error) {
	v := a.str(key)
	if !snowflakeRe.MatchString(v) {
		return "", &apiError{400, key + " must be a discord snowflake id"}
	}
	return v, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

const tacitusTag = " -- tacitus"
const maxMessageChars = 2000 // discord's cap

// applyTacitusTag: bouncer precedent (oz, dec 11 2026) — every message
// tacitus sends ends with the tag, appended server-side if missing,
// never doubled, body truncated never the tag.
func applyTacitusTag(text string) string {
	body := strings.TrimSpace(text)
	if strings.HasSuffix(body, strings.TrimSpace(tacitusTag)) {
		body = strings.TrimSpace(body[:len(body)-len(strings.TrimSpace(tacitusTag))])
	}
	budget := maxMessageChars - len(tacitusTag)
	if len([]rune(body)) > budget {
		body = strings.TrimSpace(string([]rune(body)[:budget]))
	}
	if body == "" {
		return strings.TrimSpace(tacitusTag)
	}
	return body + tacitusTag
}

type toolFunc func(ctx context.Context, a args) (any, int, error)

type service struct {
	discord *discordClient
	audit   *auditLog
	signer  *signer
}

var readTools = map[string]bool{
	"health": true, "whoami": true, "guilds_list": true, "guild_get": true,
	"channels_list": true, "channel_get": true, "roles_list": true,
	"messages_list": true, "message_get": true, "threads_list": true,
	"invites_list": true, "members_list": true, "member_get": true,
	"audit_log": true, "structure_diff": true,
}

var destructiveTools = map[string]bool{
	"channel_delete": true, "role_delete": true, "message_delete": true,
	"invite_delete": true, "member_kick": true, "member_ban": true,
	"member_unban": true,
}

func (s *service) tools() map[string]toolFunc {
	d := s.discord
	// passthrough helper: one discord call, raw json back.
	call := func(method string, pathFn func(a args) (string, error),
		bodyFn func(a args) any) toolFunc {
		return func(ctx context.Context, a args) (any, int, error) {
			path, err := pathFn(a)
			if err != nil {
				return nil, 400, err
			}
			var body any
			if bodyFn != nil {
				body = bodyFn(a)
			}
			raw, status, err := d.do(ctx, method, path, body, a.str("reason"))
			if err != nil {
				return nil, status, err
			}
			return raw, status, nil
		}
	}
	guild := func(suffix string) func(a args) (string, error) {
		return func(a args) (string, error) {
			g, err := a.id("guild_id")
			return "/guilds/" + g + suffix, err
		}
	}
	channel := func(suffix string) func(a args) (string, error) {
		return func(a args) (string, error) {
			c, err := a.id("channel_id")
			return "/channels/" + c + suffix, err
		}
	}
	ids := func(template string, keys ...string) func(a args) (string, error) {
		return func(a args) (string, error) {
			path := template
			for _, k := range keys {
				v, err := a.id(k)
				if err != nil {
					return "", err
				}
				path = strings.Replace(path, "{"+k+"}", v, 1)
			}
			return path, nil
		}
	}
	channelBody := func(a args) any {
		return a.pick("name", "type", "topic", "parent_id", "position",
			"nsfw", "rate_limit_per_user", "permission_overwrites",
			"default_auto_archive_duration", "available_tags",
			"default_reaction_emoji", "default_sort_order",
			"default_forum_layout", "default_thread_rate_limit_per_user")
	}
	roleBody := func(a args) any {
		body := a.pick("name", "color", "hoist", "mentionable", "icon",
			"unicode_emoji")
		if a.has("permissions") {
			body["permissions"] = a["permissions"] // string integer, discord-side
		}
		if names, ok := a["permission_names"].([]any); ok {
			strs := make([]string, 0, len(names))
			for _, n := range names {
				if s, ok := n.(string); ok {
					strs = append(strs, s)
				}
			}
			if v, err := permissionsValue(strs); err == nil {
				body["permissions"] = strconv.FormatUint(v, 10)
			}
		}
		return body
	}

	tools := map[string]toolFunc{
		"health": func(ctx context.Context, a args) (any, int, error) {
			return map[string]any{
				"ok": true, "service": "casu-discord-admin",
				"token_configured":               d.token != "",
				"invite_permissions":             strconv.FormatUint(invitePermissions(), 10),
				"invite_permission_names":        []string{"administrator"},
				"scoped_alternative_permissions": strconv.FormatUint(scopedAlternativePermissions(), 10),
			}, 200, nil
		},
		"whoami":      call("GET", func(a args) (string, error) { return "/users/@me", nil }, nil),
		"guilds_list": call("GET", func(a args) (string, error) { return "/users/@me/guilds", nil }, nil),
		"guild_get": call("GET", func(a args) (string, error) {
			g, err := a.id("guild_id")
			return "/guilds/" + g + "?with_counts=true", err
		}, nil),
		"guild_edit":     s.guildEdit,
		"self_edit":      s.selfEdit,
		"channels_list":  call("GET", guild("/channels"), nil),
		"channel_get":    call("GET", channel(""), nil),
		"channel_create": call("POST", guild("/channels"), channelBody),
		"channel_edit":   call("PATCH", channel(""), channelBody),
		"channel_delete": call("DELETE", channel(""), nil),
		"channel_reorder": call("PATCH", guild("/channels"), func(a args) any {
			return a["positions"] // [{id, position, parent_id?, lock_permissions?}]
		}),
		"roles_list":  call("GET", guild("/roles"), nil),
		"role_create": call("POST", guild("/roles"), roleBody),
		"role_edit": call("PATCH",
			ids("/guilds/{guild_id}/roles/{role_id}", "guild_id", "role_id"), roleBody),
		"role_delete": call("DELETE",
			ids("/guilds/{guild_id}/roles/{role_id}", "guild_id", "role_id"), nil),
		"role_assign": call("PUT",
			ids("/guilds/{guild_id}/members/{user_id}/roles/{role_id}",
				"guild_id", "user_id", "role_id"), nil),
		"role_remove": call("DELETE",
			ids("/guilds/{guild_id}/members/{user_id}/roles/{role_id}",
				"guild_id", "user_id", "role_id"), nil),
		"overwrite_set": call("PUT",
			ids("/channels/{channel_id}/permissions/{target_id}",
				"channel_id", "target_id"),
			func(a args) any { return a.pick("type", "allow", "deny") }),
		"overwrite_clear": call("DELETE",
			ids("/channels/{channel_id}/permissions/{target_id}",
				"channel_id", "target_id"), nil),
		"messages_list": func(ctx context.Context, a args) (any, int, error) {
			c, err := a.id("channel_id")
			if err != nil {
				return nil, 400, err
			}
			q := url.Values{}
			q.Set("limit", strconv.Itoa(clamp(a.num("limit", 50), 1, 100)))
			for _, k := range []string{"before", "after", "around"} {
				if v := a.str(k); v != "" {
					if !snowflakeRe.MatchString(v) {
						return nil, 400, &apiError{400, k + " must be a snowflake id"}
					}
					q.Set(k, v)
				}
			}
			raw, status, err := d.do(ctx, "GET",
				"/channels/"+c+"/messages?"+q.Encode(), nil, "")
			return raw, status, err
		},
		"message_get": call("GET",
			ids("/channels/{channel_id}/messages/{message_id}",
				"channel_id", "message_id"), nil),
		"message_send": func(ctx context.Context, a args) (any, int, error) {
			c, err := a.id("channel_id")
			if err != nil {
				return nil, 400, err
			}
			content := a.str("content")
			if strings.TrimSpace(content) == "" {
				return nil, 400, &apiError{400, "content required"}
			}
			body := map[string]any{"content": applyTacitusTag(content)}
			if reply := a.str("reply_to_message_id"); reply != "" {
				if !snowflakeRe.MatchString(reply) {
					return nil, 400, &apiError{400, "reply_to_message_id must be a snowflake id"}
				}
				body["message_reference"] = map[string]any{"message_id": reply}
			}
			raw, status, err := d.do(ctx, "POST", "/channels/"+c+"/messages", body, "")
			return raw, status, err
		},
		"message_edit": func(ctx context.Context, a args) (any, int, error) {
			path, err := ids("/channels/{channel_id}/messages/{message_id}",
				"channel_id", "message_id")(a)
			if err != nil {
				return nil, 400, err
			}
			content := a.str("content")
			if strings.TrimSpace(content) == "" {
				return nil, 400, &apiError{400, "content required"}
			}
			raw, status, err := d.do(ctx, "PATCH", path,
				map[string]any{"content": applyTacitusTag(content)}, "")
			return raw, status, err
		},
		"message_delete": call("DELETE",
			ids("/channels/{channel_id}/messages/{message_id}",
				"channel_id", "message_id"), nil),
		"message_pin": call("PUT",
			ids("/channels/{channel_id}/pins/{message_id}",
				"channel_id", "message_id"), nil),
		"message_unpin": call("DELETE",
			ids("/channels/{channel_id}/pins/{message_id}",
				"channel_id", "message_id"), nil),
		"threads_list": func(ctx context.Context, a args) (any, int, error) {
			if a.str("channel_id") != "" {
				c, err := a.id("channel_id")
				if err != nil {
					return nil, 400, err
				}
				limit := clamp(a.num("limit", 50), 1, 100)
				raw, status, err := d.do(ctx, "GET", fmt.Sprintf(
					"/channels/%s/threads/archived/public?limit=%d", c, limit), nil, "")
				return raw, status, err
			}
			g, err := a.id("guild_id")
			if err != nil {
				return nil, 400, err
			}
			raw, status, err := d.do(ctx, "GET", "/guilds/"+g+"/threads/active", nil, "")
			return raw, status, err
		},
		"thread_create": func(ctx context.Context, a args) (any, int, error) {
			c, err := a.id("channel_id")
			if err != nil {
				return nil, 400, err
			}
			if strings.TrimSpace(a.str("name")) == "" {
				return nil, 400, &apiError{400, "name required"}
			}
			body := a.pick("name", "type", "auto_archive_duration", "invitable",
				"rate_limit_per_user", "applied_tags")
			// forum posts: discord requires a seed message object.
			// content passes through as written — no signature tag
			// (oz, dec 14 2026: tacitus account posts are tacitus's voice).
			if msg, ok := a["message"].(map[string]any); ok {
				content, _ := msg["content"].(string)
				if strings.TrimSpace(content) == "" {
					return nil, 400, &apiError{400, "message.content required"}
				}
				if len([]rune(content)) > maxMessageChars {
					return nil, 400, &apiError{400, "message.content over 2000 chars"}
				}
				body["message"] = map[string]any{"content": content}
				delete(body, "type")
			}
			path := "/channels/" + c + "/threads"
			if msg := a.str("message_id"); msg != "" {
				if !snowflakeRe.MatchString(msg) {
					return nil, 400, &apiError{400, "message_id must be a snowflake id"}
				}
				path = "/channels/" + c + "/messages/" + msg + "/threads"
				delete(body, "type")
			}
			raw, status, err := d.do(ctx, "POST", path, body, a.str("reason"))
			return raw, status, err
		},
		"thread_archive": func(ctx context.Context, a args) (any, int, error) {
			t, err := a.id("thread_id")
			if err != nil {
				return nil, 400, err
			}
			archived := true
			if a.has("archived") {
				archived = a.boolean("archived")
			}
			raw, status, err := d.do(ctx, "PATCH", "/channels/"+t,
				map[string]any{"archived": archived}, a.str("reason"))
			return raw, status, err
		},
		"invites_list": func(ctx context.Context, a args) (any, int, error) {
			if a.str("channel_id") != "" {
				c, err := a.id("channel_id")
				if err != nil {
					return nil, 400, err
				}
				raw, status, err := d.do(ctx, "GET", "/channels/"+c+"/invites", nil, "")
				return raw, status, err
			}
			g, err := a.id("guild_id")
			if err != nil {
				return nil, 400, err
			}
			raw, status, err := d.do(ctx, "GET", "/guilds/"+g+"/invites", nil, "")
			return raw, status, err
		},
		"invite_create": call("POST", channel("/invites"), func(a args) any {
			return a.pick("max_age", "max_uses", "temporary", "unique",
				"target_type", "target_user_id")
		}),
		"invite_delete": func(ctx context.Context, a args) (any, int, error) {
			code := a.str("code")
			if !inviteCodeRe.MatchString(code) {
				return nil, 400, &apiError{400, "code must be an invite code"}
			}
			raw, status, err := d.do(ctx, "DELETE", "/invites/"+code, nil, a.str("reason"))
			return raw, status, err
		},
		"members_list": func(ctx context.Context, a args) (any, int, error) {
			g, err := a.id("guild_id")
			if err != nil {
				return nil, 400, err
			}
			q := url.Values{}
			q.Set("limit", strconv.Itoa(clamp(a.num("limit", 100), 1, 200)))
			if after := a.str("after"); after != "" {
				if !snowflakeRe.MatchString(after) {
					return nil, 400, &apiError{400, "after must be a snowflake id"}
				}
				q.Set("after", after)
			}
			raw, status, err := d.do(ctx, "GET",
				"/guilds/"+g+"/members?"+q.Encode(), nil, "")
			return raw, status, err
		},
		"member_get": call("GET",
			ids("/guilds/{guild_id}/members/{user_id}", "guild_id", "user_id"), nil),
		"member_kick": call("DELETE",
			ids("/guilds/{guild_id}/members/{user_id}", "guild_id", "user_id"), nil),
		"member_ban": call("PUT",
			ids("/guilds/{guild_id}/bans/{user_id}", "guild_id", "user_id"),
			func(a args) any { return a.pick("delete_message_seconds") }),
		"member_unban": call("DELETE",
			ids("/guilds/{guild_id}/bans/{user_id}", "guild_id", "user_id"), nil),
		"member_timeout": func(ctx context.Context, a args) (any, int, error) {
			path, err := ids("/guilds/{guild_id}/members/{user_id}",
				"guild_id", "user_id")(a)
			if err != nil {
				return nil, 400, err
			}
			var until any
			if a.has("minutes") {
				mins := a.num("minutes", 0)
				if mins < 0 || mins > 40320 { // discord cap: 28 days
					return nil, 400, &apiError{400, "minutes must be 0..40320 (28 days); 0 clears"}
				}
				if mins > 0 {
					until = time.Now().UTC().Add(
						time.Duration(mins) * time.Minute).Format(time.RFC3339)
				}
			} else if u := a.str("until"); u != "" {
				if _, err := time.Parse(time.RFC3339, u); err != nil {
					return nil, 400, &apiError{400, "until must be rfc3339"}
				}
				until = u
			} else {
				return nil, 400, &apiError{400, "minutes or until required"}
			}
			raw, status, err := d.do(ctx, "PATCH", path,
				map[string]any{"communication_disabled_until": until}, a.str("reason"))
			return raw, status, err
		},
		"member_nickname": func(ctx context.Context, a args) (any, int, error) {
			path, err := ids("/guilds/{guild_id}/members/{user_id}",
				"guild_id", "user_id")(a)
			if err != nil {
				return nil, 400, err
			}
			var nick any
			if a.has("nick") && a.str("nick") != "" {
				if len([]rune(a.str("nick"))) > 32 {
					return nil, 400, &apiError{400, "nick max 32 chars"}
				}
				nick = a.str("nick")
			}
			raw, status, err := d.do(ctx, "PATCH", path,
				map[string]any{"nick": nick}, a.str("reason"))
			return raw, status, err
		},
		"audit_log": func(ctx context.Context, a args) (any, int, error) {
			g, err := a.id("guild_id")
			if err != nil {
				return nil, 400, err
			}
			q := url.Values{}
			q.Set("limit", strconv.Itoa(clamp(a.num("limit", 50), 1, 100)))
			if a.has("action_type") {
				q.Set("action_type", strconv.Itoa(a.num("action_type", 0)))
			}
			if u := a.str("user_id"); u != "" {
				if !snowflakeRe.MatchString(u) {
					return nil, 400, &apiError{400, "user_id must be a snowflake id"}
				}
				q.Set("user_id", u)
			}
			raw, status, err := d.do(ctx, "GET",
				"/guilds/"+g+"/audit-logs?"+q.Encode(), nil, "")
			return raw, status, err
		},
		"structure_diff": func(ctx context.Context, a args) (any, int, error) {
			return s.structure(ctx, a, false)
		},
		"apply_structure": func(ctx context.Context, a args) (any, int, error) {
			// dry-run unless confirm=true — same gate shape as destructive.
			return s.structure(ctx, a, a.boolean("confirm"))
		},
	}
	for name, fn := range s.extraTools() {
		tools[name] = fn
	}
	for name := range extraReadTools {
		readTools[name] = true
	}
	for name := range extraDestructiveTools {
		destructiveTools[name] = true
	}
	return tools
}

// dispatch runs one tool with guardrails + audit. rawArgs is the exact
// request body (hashed into the audit row).
func (s *service) dispatch(ctx context.Context, name string, rawArgs []byte) (any, int) {
	tools := s.tools()
	fn, ok := tools[name]
	if !ok {
		return map[string]any{"ok": false, "error": "unknown tool " + name}, 404
	}
	var a args
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &a); err != nil {
			return map[string]any{"ok": false, "error": "args must be a json object"}, 400
		}
	}
	if a == nil {
		a = args{}
	}
	mutating := !readTools[name]
	confirm := a.boolean("confirm")
	hasReason := strings.TrimSpace(a.str("reason")) != ""
	finish := func(result any, status int) (any, int) {
		if mutating {
			okFlag := status < 400
			s.audit.record(name, rawArgs, confirm, hasReason, status, okFlag)
		}
		return result, status
	}
	if destructiveTools[name] && (!confirm || !hasReason) {
		return finish(map[string]any{
			"ok": false,
			"error": name + " is destructive: requires confirm=true and a " +
				"non-empty reason, and oz's explicit ask in the current conversation",
		}, 400)
	}
	data, status, err := fn(ctx, a)
	if err != nil {
		if status == 0 {
			status = 502
		}
		return finish(map[string]any{
			"ok": false, "status": status, "error": err.Error(),
		}, status)
	}
	if raw, isRaw := data.(json.RawMessage); isRaw {
		var decoded any
		if json.Unmarshal(raw, &decoded) == nil {
			data = decoded
		}
	}
	return finish(map[string]any{"ok": true, "data": data}, 200)
}

func toolNames() []string {
	s := &service{}
	names := make([]string, 0, 48)
	for name := range s.tools() {
		names = append(names, name)
	}
	return names
}
