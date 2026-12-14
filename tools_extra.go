package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// comprehensive admin surface (oz, dec 14 2026 ~01:52 cst: "include all
// of the actions that the bot might do"). table-driven: one row per
// discord api v10 bot-accessible endpoint, tiers consistent with the
// core tools — reads free, writes explicit-ask (mcp descriptions),
// destructive confirm+reason enforced by the dispatcher, everything
// mutating audit-logged. integration: merge extraTools() into tools(),
// extraReadTools into readTools, extraDestructiveTools into
// destructiveTools. secrets (webhook tokens) are redacted from every
// response and never enter args, so the audit hash never covers one.
//
// documented exclusions (spec): guild_delete (not offered — a stray
// call must not be able to nuke a server), ownership transfer (api
// forbids bots), gateway/intent features (presence, voice state
// events, interaction receipt), user-oauth surfaces. application
// commands can be registered here but this rest-only service cannot
// receive interactions — registered commands will not reply.

type tier int

const (
	tierRead tier = iota
	tierWrite
	tierDestructive
)

type endpoint struct {
	name   string
	method string
	path   string // {placeholder} segments filled from args
	body   []string
	query  []string
	tier   tier
}

var endpoints = []endpoint{
	// guild
	{"guild_preview", "GET", "/guilds/{guild_id}/preview", nil, nil, tierRead},
	{"guild_vanity_url", "GET", "/guilds/{guild_id}/vanity-url", nil, nil, tierRead},
	{"guild_widget_get", "GET", "/guilds/{guild_id}/widget", nil, nil, tierRead},
	{"guild_widget_edit", "PATCH", "/guilds/{guild_id}/widget", []string{"enabled", "channel_id"}, nil, tierWrite},
	{"welcome_screen_get", "GET", "/guilds/{guild_id}/welcome-screen", nil, nil, tierRead},
	{"welcome_screen_edit", "PATCH", "/guilds/{guild_id}/welcome-screen", []string{"enabled", "description", "welcome_channels"}, nil, tierWrite},
	{"onboarding_get", "GET", "/guilds/{guild_id}/onboarding", nil, nil, tierRead},
	{"onboarding_edit", "PUT", "/guilds/{guild_id}/onboarding", []string{"prompts", "default_channel_ids", "enabled", "mode"}, nil, tierWrite},
	{"templates_list", "GET", "/guilds/{guild_id}/templates", nil, nil, tierRead},
	{"template_create", "POST", "/guilds/{guild_id}/templates", []string{"name", "description"}, nil, tierWrite},
	{"template_sync", "PUT", "/guilds/{guild_id}/templates/{template_code}", nil, nil, tierWrite},
	{"template_edit", "PATCH", "/guilds/{guild_id}/templates/{template_code}", []string{"name", "description"}, nil, tierWrite},
	{"template_delete", "DELETE", "/guilds/{guild_id}/templates/{template_code}", nil, nil, tierDestructive},
	{"integrations_list", "GET", "/guilds/{guild_id}/integrations", nil, nil, tierRead},
	{"integration_delete", "DELETE", "/guilds/{guild_id}/integrations/{integration_id}", nil, nil, tierDestructive},
	{"voice_regions_list", "GET", "/voice/regions", nil, nil, tierRead},
	{"leave_guild", "DELETE", "/users/@me/guilds/{guild_id}", nil, nil, tierDestructive},
	// members / moderation
	{"bans_list", "GET", "/guilds/{guild_id}/bans", nil, []string{"limit", "before", "after"}, tierRead},
	{"ban_get", "GET", "/guilds/{guild_id}/bans/{user_id}", nil, nil, tierRead},
	{"prune_count", "GET", "/guilds/{guild_id}/prune", nil, []string{"days", "include_roles"}, tierRead},
	{"prune", "POST", "/guilds/{guild_id}/prune", []string{"days", "compute_prune_count", "include_roles"}, nil, tierDestructive},
	{"member_voice_edit", "PATCH", "/guilds/{guild_id}/members/{user_id}", []string{"channel_id", "mute", "deaf"}, nil, tierWrite},
	// messages
	{"pins_list", "GET", "/channels/{channel_id}/pins", nil, nil, tierRead},
	{"message_crosspost", "POST", "/channels/{channel_id}/messages/{message_id}/crosspost", nil, nil, tierWrite},
	{"reaction_add", "PUT", "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me", nil, nil, tierWrite},
	{"reaction_remove_own", "DELETE", "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/@me", nil, nil, tierWrite},
	{"reaction_remove_user", "DELETE", "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}/{user_id}", nil, nil, tierWrite},
	{"reaction_remove_all", "DELETE", "/channels/{channel_id}/messages/{message_id}/reactions", nil, nil, tierWrite},
	{"reaction_remove_emoji", "DELETE", "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}", nil, nil, tierWrite},
	{"reaction_users_list", "GET", "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}", nil, []string{"limit", "after", "type"}, tierRead},
	{"poll_voters_list", "GET", "/channels/{channel_id}/polls/{message_id}/answers/{answer_id}", nil, []string{"limit", "after"}, tierRead},
	{"poll_end", "POST", "/channels/{channel_id}/polls/{message_id}/expire", nil, nil, tierWrite},
	// threads
	{"threads_active_list", "GET", "/guilds/{guild_id}/threads/active", nil, nil, tierRead},
	{"threads_archived_public_list", "GET", "/channels/{channel_id}/threads/archived/public", nil, []string{"limit", "before"}, tierRead},
	{"threads_archived_private_list", "GET", "/channels/{channel_id}/threads/archived/private", nil, []string{"limit", "before"}, tierRead},
	{"threads_archived_joined_list", "GET", "/channels/{channel_id}/users/@me/threads/archived/private", nil, []string{"limit", "before"}, tierRead},
	{"thread_join", "PUT", "/channels/{channel_id}/thread-members/@me", nil, nil, tierWrite},
	{"thread_leave", "DELETE", "/channels/{channel_id}/thread-members/@me", nil, nil, tierWrite},
	{"thread_add_member", "PUT", "/channels/{channel_id}/thread-members/{user_id}", nil, nil, tierWrite},
	{"thread_remove_member", "DELETE", "/channels/{channel_id}/thread-members/{user_id}", nil, nil, tierWrite},
	{"thread_members_list", "GET", "/channels/{channel_id}/thread-members", nil, nil, tierRead},
	{"thread_member_get", "GET", "/channels/{channel_id}/thread-members/{user_id}", nil, nil, tierRead},
	// channels
	{"channel_follow", "POST", "/channels/{channel_id}/followers", []string{"webhook_channel_id"}, nil, tierWrite},
	{"typing", "POST", "/channels/{channel_id}/typing", nil, nil, tierWrite},
	// webhooks (token-bearing responses redacted in extraTools)
	{"webhooks_list", "GET", "/guilds/{guild_id}/webhooks", nil, nil, tierRead},
	{"channel_webhooks_list", "GET", "/channels/{channel_id}/webhooks", nil, nil, tierRead},
	{"webhook_get", "GET", "/webhooks/{webhook_id}", nil, nil, tierRead},
	{"webhook_edit", "PATCH", "/webhooks/{webhook_id}", []string{"name", "channel_id"}, nil, tierWrite},
	{"webhook_delete", "DELETE", "/webhooks/{webhook_id}", nil, nil, tierDestructive},
	// emojis
	{"emojis_list", "GET", "/guilds/{guild_id}/emojis", nil, nil, tierRead},
	{"emoji_get", "GET", "/guilds/{guild_id}/emojis/{emoji_id}", nil, nil, tierRead},
	{"emoji_edit", "PATCH", "/guilds/{guild_id}/emojis/{emoji_id}", []string{"name", "roles"}, nil, tierWrite},
	{"emoji_delete", "DELETE", "/guilds/{guild_id}/emojis/{emoji_id}", nil, nil, tierDestructive},
	// stickers
	{"stickers_list", "GET", "/guilds/{guild_id}/stickers", nil, nil, tierRead},
	{"sticker_get", "GET", "/guilds/{guild_id}/stickers/{sticker_id}", nil, nil, tierRead},
	{"sticker_edit", "PATCH", "/guilds/{guild_id}/stickers/{sticker_id}", []string{"name", "description", "tags"}, nil, tierWrite},
	{"sticker_delete", "DELETE", "/guilds/{guild_id}/stickers/{sticker_id}", nil, nil, tierDestructive},
	// scheduled events + stage instances
	{"events_list", "GET", "/guilds/{guild_id}/scheduled-events", nil, []string{"with_user_count"}, tierRead},
	{"event_get", "GET", "/guilds/{guild_id}/scheduled-events/{event_id}", nil, []string{"with_user_count"}, tierRead},
	{"event_create", "POST", "/guilds/{guild_id}/scheduled-events", []string{"channel_id", "name", "description", "scheduled_start_time", "scheduled_end_time", "privacy_level", "entity_type", "entity_metadata", "image"}, nil, tierWrite},
	{"event_edit", "PATCH", "/guilds/{guild_id}/scheduled-events/{event_id}", []string{"channel_id", "name", "description", "scheduled_start_time", "scheduled_end_time", "privacy_level", "entity_type", "entity_metadata", "status", "image"}, nil, tierWrite},
	{"event_delete", "DELETE", "/guilds/{guild_id}/scheduled-events/{event_id}", nil, nil, tierDestructive},
	{"event_users_list", "GET", "/guilds/{guild_id}/scheduled-events/{event_id}/users", nil, []string{"limit", "before", "after", "with_member"}, tierRead},
	{"stage_create", "POST", "/stage-instances", []string{"channel_id", "topic", "privacy_level", "send_start_notification"}, nil, tierWrite},
	{"stage_get", "GET", "/stage-instances/{channel_id}", nil, nil, tierRead},
	{"stage_edit", "PATCH", "/stage-instances/{channel_id}", []string{"topic", "privacy_level"}, nil, tierWrite},
	{"stage_delete", "DELETE", "/stage-instances/{channel_id}", nil, nil, tierDestructive},
	// automod
	{"automod_rules_list", "GET", "/guilds/{guild_id}/auto-moderation/rules", nil, nil, tierRead},
	{"automod_rule_get", "GET", "/guilds/{guild_id}/auto-moderation/rules/{rule_id}", nil, nil, tierRead},
	{"automod_rule_create", "POST", "/guilds/{guild_id}/auto-moderation/rules", []string{"name", "event_type", "trigger_type", "trigger_metadata", "actions", "enabled", "exempt_roles", "exempt_channels"}, nil, tierWrite},
	{"automod_rule_edit", "PATCH", "/guilds/{guild_id}/auto-moderation/rules/{rule_id}", []string{"name", "event_type", "trigger_metadata", "actions", "enabled", "exempt_roles", "exempt_channels"}, nil, tierWrite},
	{"automod_rule_delete", "DELETE", "/guilds/{guild_id}/auto-moderation/rules/{rule_id}", nil, nil, tierDestructive},
	// soundboard (bot-accessible per api v10; send needs voice state —
	// the bot must be in the voice channel, which rest-only can't join:
	// send will error plainly until a gateway exists, documented)
	{"soundboard_list", "GET", "/guilds/{guild_id}/soundboard-sounds", nil, nil, tierRead},
	{"soundboard_create", "POST", "/guilds/{guild_id}/soundboard-sounds", []string{"name", "sound", "volume", "emoji_id", "emoji_name"}, nil, tierWrite},
	{"soundboard_edit", "PATCH", "/guilds/{guild_id}/soundboard-sounds/{sound_id}", []string{"name", "volume", "emoji_id", "emoji_name"}, nil, tierWrite},
	{"soundboard_delete", "DELETE", "/guilds/{guild_id}/soundboard-sounds/{sound_id}", nil, nil, tierDestructive},
	{"soundboard_send", "POST", "/channels/{channel_id}/send-soundboard-sound", []string{"sound_id", "source_guild_id"}, nil, tierWrite},
	// users / dm (group dms impossible for bots — documented)
	{"user_get", "GET", "/users/{user_id}", nil, nil, tierRead},
	{"dm_create", "POST", "/users/@me/channels", []string{"recipient_id"}, nil, tierWrite},
	// application commands (registration only; no interaction receipt)
	{"commands_global_list", "GET", "/applications/{application_id}/commands", nil, []string{"with_localizations"}, tierRead},
	{"command_global_create", "POST", "/applications/{application_id}/commands", []string{"name", "description", "options", "type", "default_member_permissions", "dm_permission", "nsfw"}, nil, tierWrite},
	{"command_global_edit", "PATCH", "/applications/{application_id}/commands/{command_id}", []string{"name", "description", "options", "default_member_permissions", "dm_permission", "nsfw"}, nil, tierWrite},
	{"command_global_delete", "DELETE", "/applications/{application_id}/commands/{command_id}", nil, nil, tierDestructive},
	{"commands_guild_list", "GET", "/applications/{application_id}/guilds/{guild_id}/commands", nil, []string{"with_localizations"}, tierRead},
	{"command_guild_create", "POST", "/applications/{application_id}/guilds/{guild_id}/commands", []string{"name", "description", "options", "type", "default_member_permissions", "nsfw"}, nil, tierWrite},
	{"command_guild_edit", "PATCH", "/applications/{application_id}/guilds/{guild_id}/commands/{command_id}", []string{"name", "description", "options", "default_member_permissions", "nsfw"}, nil, tierWrite},
	{"command_guild_delete", "DELETE", "/applications/{application_id}/guilds/{guild_id}/commands/{command_id}", nil, nil, tierDestructive},
	// invites / roles
	{"invite_get", "GET", "/invites/{invite_code}", nil, []string{"with_counts", "with_expiration", "guild_scheduled_event_id"}, tierRead},
	{"role_get", "GET", "/guilds/{guild_id}/roles/{role_id}", nil, nil, tierRead},
	{"role_reorder", "PATCH", "/guilds/{guild_id}/roles", []string{"positions"}, nil, tierWrite},
}

var placeholderRe = regexp.MustCompile(`\{([a-z_]+)\}`)
var codeRe = regexp.MustCompile(`^[A-Za-z0-9-]{2,64}$`)

func fillPath(template string, a args) (string, error) {
	var fillErr error
	path := placeholderRe.ReplaceAllStringFunc(template, func(m string) string {
		key := placeholderRe.FindStringSubmatch(m)[1]
		switch key {
		case "emoji":
			v := a.str(key)
			if v == "" {
				fillErr = &apiError{400, "emoji required (unicode char or name:id)"}
				return m
			}
			return url.PathEscape(v)
		case "invite_code", "template_code":
			v := a.str(key)
			if !codeRe.MatchString(v) {
				fillErr = &apiError{400, key + " malformed"}
				return m
			}
			return v
		case "answer_id":
			v := a.str(key)
			if _, err := strconv.Atoi(v); err != nil {
				fillErr = &apiError{400, "answer_id must be numeric"}
				return m
			}
			return v
		default: // snowflakes
			v, err := a.id(key)
			if err != nil {
				fillErr = err
				return m
			}
			return v
		}
	})
	if fillErr != nil {
		return "", fillErr
	}
	return path, nil
}

// redactSecrets strips token fields recursively from a discord
// response before it leaves the service (webhook tokens are secrets).
func redactSecrets(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, val := range t {
				if k == "token" {
					continue
				}
				out[k] = walk(val)
			}
			return out
		case []any:
			out := make([]any, len(t))
			for i, e := range t {
				out[i] = walk(e)
			}
			return out
		default:
			return x
		}
	}
	clean, err := json.Marshal(walk(v))
	if err != nil {
		return json.RawMessage("null")
	}
	return clean
}

func (s *service) endpointTool(ep endpoint) toolFunc {
	return func(ctx context.Context, a args) (any, int, error) {
		path, err := fillPath(ep.path, a)
		if err != nil {
			return nil, 400, err
		}
		if len(ep.query) > 0 {
			q := url.Values{}
			for _, k := range ep.query {
				if v, ok := a[k]; ok {
					q.Set(k, fmt.Sprintf("%v", v))
				}
			}
			if len(q) > 0 {
				path += "?" + q.Encode()
			}
		}
		var body any
		if ep.body != nil {
			body = a.pick(ep.body...)
			// role_reorder takes a bare array body
			if ep.name == "role_reorder" {
				positions, ok := a["positions"].([]any)
				if !ok || len(positions) == 0 {
					return nil, 400, &apiError{400, "positions must be a non-empty array of {id, position}"}
				}
				body = positions
			}
		}
		raw, status, err := s.discord.do(ctx, ep.method, path, body, a.str("reason"))
		if err != nil {
			return nil, status, err
		}
		return redactSecrets(raw), status, nil
	}
}

// --- special handlers ---

// bulkDelete: 2-100 message ids, discord rejects any older than 14
// days (whole call fails). destructive tier: confirm+reason upstream.
func (s *service) bulkDelete(ctx context.Context, a args) (any, int, error) {
	channelID, err := a.id("channel_id")
	if err != nil {
		return nil, 400, err
	}
	rawIDs, ok := a["message_ids"].([]any)
	if !ok || len(rawIDs) < 2 || len(rawIDs) > 100 {
		return nil, 400, &apiError{400, "message_ids must be an array of 2-100 ids (discord cap; ids older than 14 days fail the whole call)"}
	}
	ids := make([]string, 0, len(rawIDs))
	for _, v := range rawIDs {
		id, ok := v.(string)
		if !ok || !snowflakeRe.MatchString(id) {
			return nil, 400, &apiError{400, "every message_id must be a snowflake"}
		}
		ids = append(ids, id)
	}
	raw, status, err := s.discord.do(ctx, "POST",
		"/channels/"+channelID+"/messages/bulk-delete",
		map[string]any{"messages": ids}, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

// webhook token store: state file mode 600, webhook_id -> token.
// populated at create; execute reads it. tokens never return to mcp,
// never enter args (so never audit-hashed), never logged.
func webhookStorePath() string {
	if p := os.Getenv("DISCORD_ADMIN_WEBHOOK_STORE"); p != "" {
		return p
	}
	return "state/webhook-tokens.json"
}

func loadWebhookTokens() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile(webhookStorePath())
	if err == nil {
		json.Unmarshal(data, &out)
	}
	return out
}

func saveWebhookToken(id, token string) error {
	tokens := loadWebhookTokens()
	tokens[id] = token
	data, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	path := webhookStorePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *service) webhookCreate(ctx context.Context, a args) (any, int, error) {
	channelID, err := a.id("channel_id")
	if err != nil {
		return nil, 400, err
	}
	body := a.pick("name")
	if a.has("avatar") && a.str("avatar") != "" {
		uri, err := imageDataURI("avatar", a.str("avatar"))
		if err != nil {
			return nil, 400, err
		}
		body["avatar"] = uri
	}
	raw, status, err := s.discord.do(ctx, "POST", "/channels/"+channelID+"/webhooks", body, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	var created struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if json.Unmarshal(raw, &created) == nil && created.ID != "" && created.Token != "" {
		if err := saveWebhookToken(created.ID, created.Token); err != nil {
			return nil, 500, &apiError{500, "webhook created but token store write failed; delete and recreate"}
		}
	}
	return redactSecrets(raw), status, nil
}

func (s *service) webhookExecute(ctx context.Context, a args) (any, int, error) {
	webhookID, err := a.id("webhook_id")
	if err != nil {
		return nil, 400, err
	}
	token, ok := loadWebhookTokens()[webhookID]
	if !ok {
		return nil, 400, &apiError{400, "no stored token for this webhook (created elsewhere?); execute only works for webhooks this service created"}
	}
	body := a.pick("content", "username", "avatar_url", "embeds", "allowed_mentions")
	if content := a.str("content"); content != "" {
		body["content"] = prepareMessageContent(content)
	}
	path := "/webhooks/" + webhookID + "/" + token + "?wait=true"
	raw, status, err := s.discord.do(ctx, "POST", path, body, "")
	if err != nil {
		// discord error bodies don't echo the token; still, keep it plain
		return nil, status, &apiError{status, "webhook execute rejected by discord"}
	}
	return redactSecrets(raw), status, nil
}

// dmSend: explicit-ask only (mcp description); recipient
// must share a guild with the bot or discord rejects. group dms are
// impossible for bots.
func (s *service) dmSend(ctx context.Context, a args) (any, int, error) {
	channelID, err := a.id("channel_id")
	if err != nil {
		return nil, 400, err
	}
	content := strings.TrimSpace(a.str("content"))
	if content == "" {
		return nil, 400, &apiError{400, "content required"}
	}
	body := map[string]any{"content": prepareMessageContent(content)}
	if a.has("embeds") {
		body["embeds"] = a["embeds"]
	}
	raw, status, err := s.discord.do(ctx, "POST", "/channels/"+channelID+"/messages", body, "")
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

// messageSendRich: embeds passthrough (components excluded — rest-only
// service can't receive the interactions they'd generate).
func (s *service) messageSendRich(ctx context.Context, a args) (any, int, error) {
	channelID, err := a.id("channel_id")
	if err != nil {
		return nil, 400, err
	}
	body := a.pick("embeds", "allowed_mentions", "message_reference", "poll")
	if content := strings.TrimSpace(a.str("content")); content != "" {
		body["content"] = prepareMessageContent(content)
	}
	if len(body) == 0 {
		return nil, 400, &apiError{400, "content and/or embeds required"}
	}
	raw, status, err := s.discord.do(ctx, "POST", "/channels/"+channelID+"/messages", body, "")
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

var safeFilenameRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = safeFilenameRe.ReplaceAllString(name, "_")
	name = strings.TrimLeft(name, ".")
	if name == "" {
		name = "attachment.bin"
	}
	if len(name) > 100 {
		name = name[:100]
	}
	return name
}

const maxAttachmentBytes = 8 << 20 // discord base upload cap, conservative

// doMultipart: one multipart/form-data call with payload_json + file.
func (c *discordClient) doMultipart(ctx context.Context, method, path string, payload any, filename string, fileBytes []byte, reason string) (json.RawMessage, int, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, &apiError{400, "unmarshalable payload"}
		}
		part, _ := mw.CreateFormField("payload_json")
		part.Write(data)
	}
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files[0]"; filename="%s"`, filename))
	hdr.Set("Content-Type", "application/octet-stream")
	part, err := mw.CreatePart(hdr)
	if err != nil {
		return nil, 0, err
	}
	part.Write(fileBytes)
	mw.Close()

	req, err := http.NewRequestWithContext(ctx, method, c.base+path, &buf)
	if err != nil {
		return nil, 0, &apiError{400, err.Error()}
	}
	req.Header.Set("authorization", "Bot "+c.token)
	req.Header.Set("user-agent", "DiscordBot (https://github.com/ozmos343/casu-discord-admin, 0.1.0)")
	req.Header.Set("content-type", mw.FormDataContentType())
	if reason != "" {
		req.Header.Set("x-audit-log-reason", url.QueryEscape(reason))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, &apiError{502, "discord unreachable: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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

func decodeBase64Field(field, s string, cap int) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, &apiError{400, field + ": not valid base64"}
	}
	if len(raw) == 0 || len(raw) > cap {
		return nil, &apiError{400, fmt.Sprintf("%s: size must be 1..%d bytes decoded", field, cap)}
	}
	return raw, nil
}

// messageSendAttachment: base64 file in args (audit hashes args; the
// file bytes are hashed, never stored in the log).
func (s *service) messageSendAttachment(ctx context.Context, a args) (any, int, error) {
	channelID, err := a.id("channel_id")
	if err != nil {
		return nil, 400, err
	}
	fileBytes, err := decodeBase64Field("file_base64", a.str("file_base64"), maxAttachmentBytes)
	if err != nil {
		return nil, 400, err
	}
	payload := map[string]any{}
	if content := strings.TrimSpace(a.str("content")); content != "" {
		payload["content"] = prepareMessageContent(content)
	}
	if a.has("embeds") {
		payload["embeds"] = a["embeds"]
	}
	raw, status, err := s.discord.doMultipart(ctx, "POST",
		"/channels/"+channelID+"/messages", payload,
		sanitizeFilename(a.str("filename")), fileBytes, "")
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

// emojiCreate: image as base64 -> data uri (discord caps emoji images
// at 256kb; enforced here).
func (s *service) emojiCreate(ctx context.Context, a args) (any, int, error) {
	guildID, err := a.id("guild_id")
	if err != nil {
		return nil, 400, err
	}
	name := strings.TrimSpace(a.str("name"))
	if len(name) < 2 || len(name) > 32 {
		return nil, 400, &apiError{400, "emoji name must be 2-32 chars"}
	}
	uri, err := imageDataURI("image", a.str("image_base64"))
	if err != nil {
		return nil, 400, err
	}
	if len(uri) > 400_000 {
		return nil, 400, &apiError{400, "emoji image exceeds discord's 256kb cap"}
	}
	body := map[string]any{"name": name, "image": uri}
	if a.has("roles") {
		body["roles"] = a["roles"]
	}
	raw, status, err := s.discord.do(ctx, "POST", "/guilds/"+guildID+"/emojis", body, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

// stickerCreate: multipart per discord docs (name/description/tags +
// file png/apng/gif/lottie json, 512kb cap).
func (s *service) stickerCreate(ctx context.Context, a args) (any, int, error) {
	guildID, err := a.id("guild_id")
	if err != nil {
		return nil, 400, err
	}
	fileBytes, err := decodeBase64Field("file_base64", a.str("file_base64"), 512<<10)
	if err != nil {
		return nil, 400, err
	}
	// sticker create takes form fields, not payload_json; reuse the
	// multipart helper with payload fields encoded as json is wrong —
	// discord wants plain fields. build manually via doMultipartFields.
	raw, status, err := s.discord.doMultipartFields(ctx,
		"/guilds/"+guildID+"/stickers",
		map[string]string{
			"name":        a.str("name"),
			"description": a.str("description"),
			"tags":        a.str("tags"),
		},
		sanitizeFilename(a.str("filename")), fileBytes, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

func (c *discordClient) doMultipartFields(ctx context.Context, path string, fields map[string]string, filename string, fileBytes []byte, reason string) (json.RawMessage, int, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if v != "" {
			mw.WriteField(k, v)
		}
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return nil, 0, err
	}
	part.Write(fileBytes)
	mw.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", c.base+path, &buf)
	if err != nil {
		return nil, 0, &apiError{400, err.Error()}
	}
	req.Header.Set("authorization", "Bot "+c.token)
	req.Header.Set("user-agent", "DiscordBot (https://github.com/ozmos343/casu-discord-admin, 0.1.0)")
	req.Header.Set("content-type", mw.FormDataContentType())
	if reason != "" {
		req.Header.Set("x-audit-log-reason", url.QueryEscape(reason))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, &apiError{502, "discord unreachable: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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

// --- registry ---

var extraReadTools = map[string]bool{}
var extraDestructiveTools = map[string]bool{}

func init() {
	for _, ep := range endpoints {
		switch ep.tier {
		case tierRead:
			extraReadTools[ep.name] = true
		case tierDestructive:
			extraDestructiveTools[ep.name] = true
		}
	}
	extraDestructiveTools["bulk_delete"] = true
}

func (s *service) extraTools() map[string]toolFunc {
	tools := map[string]toolFunc{}
	for _, ep := range endpoints {
		tools[ep.name] = s.endpointTool(ep)
	}
	tools["bulk_delete"] = s.bulkDelete
	tools["webhook_create"] = s.webhookCreate
	tools["webhook_execute"] = s.webhookExecute
	tools["dm_send"] = s.dmSend
	tools["message_send_rich"] = s.messageSendRich
	tools["message_send_attachment"] = s.messageSendAttachment
	tools["emoji_create"] = s.emojiCreate
	tools["sticker_create"] = s.stickerCreate
	return tools
}
