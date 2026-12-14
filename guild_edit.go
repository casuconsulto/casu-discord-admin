package main

import (
	"context"
	"encoding/base64"
	"strings"
)

// guild_edit + self_edit (oz, dec 14 2026 ~01:51 cst): rename/re-icon
// the server, and set the bot's own profile (username/avatar/banner —
// the 960x540 + 680x240 banner art is for the bot profile, not the
// guild). images arrive as base64 png/jpeg in args; the data: uri is
// built here server-side. no url fetching — an ssrf surface for a
// cosmetic feature is not worth it. both are mutating tools, so the
// dispatcher audit-logs them (args hashed, image bytes never logged).
// register in tools(): "guild_edit": s.guildEdit, "self_edit": s.selfEdit

const maxImageBytes = 1 << 20 // ~1mb decoded cap

// imageDataURI validates base64 image bytes (magic bytes + size) and
// returns the data: uri discord expects.
func imageDataURI(field, b64 string) (string, error) {
	// tolerate a caller that already built the uri, but re-validate.
	if strings.HasPrefix(b64, "data:") {
		if i := strings.Index(b64, "base64,"); i >= 0 {
			b64 = b64[i+len("base64,"):]
		} else {
			return "", &apiError{400, field + ": data uri must be base64-encoded"}
		}
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", &apiError{400, field + ": not valid base64"}
	}
	if len(raw) == 0 {
		return "", &apiError{400, field + ": empty image"}
	}
	if len(raw) > maxImageBytes {
		return "", &apiError{400, field + ": image exceeds 1mb decoded cap"}
	}
	mime := ""
	switch {
	case len(raw) >= 8 && string(raw[:8]) == "\x89PNG\r\n\x1a\n":
		mime = "image/png"
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		mime = "image/jpeg"
	case len(raw) >= 6 && (string(raw[:6]) == "GIF87a" || string(raw[:6]) == "GIF89a"):
		mime = "image/gif"
	default:
		return "", &apiError{400, field + ": unrecognized image format (png/jpeg/gif magic bytes required)"}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw), nil
}

// guildEdit: PATCH /guilds/{id} — name, description, icon, banner.
// banner requires guild boost features on discord's side; a rejection
// surfaces plainly. public-facing: oz's explicit ask only (mcp layer).
func (s *service) guildEdit(ctx context.Context, a args) (any, int, error) {
	guildID, err := a.id("guild_id")
	if err != nil {
		return nil, 400, err
	}
	body := map[string]any{}
	if a.has("name") {
		name := strings.TrimSpace(a.str("name"))
		if name == "" || len([]rune(name)) > 100 {
			return nil, 400, &apiError{400, "name must be 1-100 chars"}
		}
		body["name"] = name
	}
	if a.has("description") {
		desc := a.str("description")
		if len([]rune(desc)) > 120 {
			return nil, 400, &apiError{400, "description caps at 120 chars"}
		}
		body["description"] = desc
	}
	for _, field := range []string{"icon", "banner"} {
		if a.has(field) {
			if a.str(field) == "" {
				body[field] = nil // explicit clear
				continue
			}
			uri, err := imageDataURI(field, a.str(field))
			if err != nil {
				return nil, 400, err
			}
			body[field] = uri
		}
	}
	if len(body) == 0 {
		return nil, 400, &apiError{400, "guild_edit: nothing to change (name/description/icon/banner)"}
	}
	raw, status, err := s.discord.do(ctx, "PATCH", "/guilds/"+guildID, body, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}

// selfEdit: PATCH /users/@me — the bot's own username, avatar, banner.
// username changes are rate-limited by discord (a few per hour);
// rejections surface plainly.
func (s *service) selfEdit(ctx context.Context, a args) (any, int, error) {
	body := map[string]any{}
	if a.has("username") {
		username := strings.TrimSpace(a.str("username"))
		if username == "" || len([]rune(username)) > 32 {
			return nil, 400, &apiError{400, "username must be 1-32 chars"}
		}
		body["username"] = username
	}
	for _, field := range []string{"avatar", "banner"} {
		if a.has(field) {
			if a.str(field) == "" {
				body[field] = nil // explicit clear
				continue
			}
			uri, err := imageDataURI(field, a.str(field))
			if err != nil {
				return nil, 400, err
			}
			body[field] = uri
		}
	}
	if len(body) == 0 {
		return nil, 400, &apiError{400, "self_edit: nothing to change (username/avatar/banner)"}
	}
	raw, status, err := s.discord.do(ctx, "PATCH", "/users/@me", body, a.str("reason"))
	if err != nil {
		return nil, status, err
	}
	return raw, status, nil
}
