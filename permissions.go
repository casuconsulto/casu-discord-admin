package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// discord permission bits (api v10). names are the lowercase forms used
// in structure json; values verified against discord's permissions docs
// dec 14 2026.
var permissionBits = map[string]uint64{
	"create_instant_invite":    1 << 0,
	"kick_members":             1 << 1,
	"ban_members":              1 << 2,
	"administrator":            1 << 3,
	"manage_channels":          1 << 4,
	"manage_guild":             1 << 5,
	"add_reactions":            1 << 6,
	"view_audit_log":           1 << 7,
	"priority_speaker":         1 << 8,
	"stream":                   1 << 9,
	"view_channel":             1 << 10,
	"send_messages":            1 << 11,
	"send_tts_messages":        1 << 12,
	"manage_messages":          1 << 13,
	"embed_links":              1 << 14,
	"attach_files":             1 << 15,
	"read_message_history":     1 << 16,
	"mention_everyone":         1 << 17,
	"use_external_emojis":      1 << 18,
	"view_guild_insights":      1 << 19,
	"connect":                  1 << 20,
	"speak":                    1 << 21,
	"mute_members":             1 << 22,
	"deafen_members":           1 << 23,
	"move_members":             1 << 24,
	"use_vad":                  1 << 25,
	"change_nickname":          1 << 26,
	"manage_nicknames":         1 << 27,
	"manage_roles":             1 << 28,
	"manage_webhooks":          1 << 29,
	"manage_guild_expressions": 1 << 30,
	"use_application_commands": 1 << 31,
	"request_to_speak":         1 << 32,
	"manage_events":            1 << 33,
	"manage_threads":           1 << 34,
	"create_public_threads":    1 << 35,
	"create_private_threads":   1 << 36,
	"use_external_stickers":    1 << 37,
	"send_messages_in_threads": 1 << 38,
	"use_embedded_activities":  1 << 39,
	"moderate_members":         1 << 40,
	"send_voice_messages":      1 << 46,
	"send_polls":               1 << 49,
}

// oz's explicit call dec 14 2026 ~01:41 cst: "i mean i want it to has
// administrator privileges tho. lol." invite integer is 8
// (administrator). the scoped set below is the documented alternative
// he declined — kept because apply_structure's role grants are
// validated against it in tests, and because downgrading later is a
// one-line change here plus a role edit in discord.
const invitePermissionsValue = 1 << 3 // administrator

var scopedAlternativeNames = []string{
	"create_instant_invite", "kick_members", "ban_members",
	"manage_channels", "manage_guild", "view_audit_log",
	"view_channel", "send_messages", "manage_messages",
	"embed_links", "attach_files", "read_message_history",
	"add_reactions", "use_external_emojis",
	"change_nickname", "manage_nicknames", "manage_roles",
	"use_application_commands",
	"manage_threads", "create_public_threads", "create_private_threads",
	"send_messages_in_threads", "moderate_members",
}

func permissionsValue(names []string) (uint64, error) {
	var v uint64
	for _, n := range names {
		bit, ok := permissionBits[strings.ToLower(strings.TrimSpace(n))]
		if !ok {
			return 0, fmt.Errorf("unknown permission name %q", n)
		}
		v |= bit
	}
	return v, nil
}

func invitePermissions() uint64 { return invitePermissionsValue }

func scopedAlternativePermissions() uint64 {
	v, err := permissionsValue(scopedAlternativeNames)
	if err != nil {
		panic(err)
	}
	return v
}

func permissionNames(v uint64) []string {
	var out []string
	for name, bit := range permissionBits {
		if v&bit != 0 {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func parsePermissionsString(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}
