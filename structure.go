package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// declarative server structure: roles + categories + channels +
// permission overwrites by role name ("@everyone" special-cased).
// idempotent by name+type+parent. dry-run by default; apply never
// deletes — guild objects absent from the structure are reported as
// orphans and left untouched. deletion stays a named, confirmed,
// per-object tool call.

type overwriteSpec struct {
	Role  string   `json:"role"`
	Allow []string `json:"allow"`
	Deny  []string `json:"deny"`
}

type roleSpec struct {
	Name            string   `json:"name"`
	PermissionNames []string `json:"permission_names"`
	Color           int      `json:"color"`
	Hoist           bool     `json:"hoist"`
	Mentionable     bool     `json:"mentionable"`
}

type channelSpec struct {
	Name       string          `json:"name"`
	Type       string          `json:"type"` // text|announcement|forum|voice|stage
	Topic      string          `json:"topic"`
	NSFW       bool            `json:"nsfw"`
	Slowmode   int             `json:"slowmode_seconds"`
	Position   int             `json:"position"`
	Overwrites []overwriteSpec `json:"overwrites"`
}

type categorySpec struct {
	Name       string          `json:"name"`
	Position   int             `json:"position"`
	Overwrites []overwriteSpec `json:"overwrites"`
	Channels   []channelSpec   `json:"channels"`
}

type structureSpec struct {
	Name       string         `json:"name"`
	Roles      []roleSpec     `json:"roles"`
	Categories []categorySpec `json:"categories"`
	Channels   []channelSpec  `json:"channels"` // uncategorized
}

var channelTypes = map[string]int{
	"text": 0, "voice": 2, "category": 4, "announcement": 5,
	"stage": 13, "forum": 15,
}

type planEntry struct {
	Action string `json:"action"` // create|update|noop|orphan
	Kind   string `json:"kind"`   // role|category|channel|overwrite
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

type guildRole struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Permissions string `json:"permissions"`
	Color       int    `json:"color"`
	Hoist       bool   `json:"hoist"`
	Mentionable bool   `json:"mentionable"`
	Managed     bool   `json:"managed"`
	Position    int    `json:"position"`
}

type guildChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Type       int    `json:"type"`
	Topic      string `json:"topic"`
	ParentID   string `json:"parent_id"`
	Position   int    `json:"position"`
	NSFW       bool   `json:"nsfw"`
	Slowmode   int    `json:"rate_limit_per_user"`
	Overwrites []struct {
		ID    string `json:"id"`
		Type  int    `json:"type"`
		Allow string `json:"allow"`
		Deny  string `json:"deny"`
	} `json:"permission_overwrites"`
}

func (s *service) fetchRoles(ctx context.Context, guildID string) ([]guildRole, error) {
	raw, _, err := s.discord.do(ctx, "GET", "/guilds/"+guildID+"/roles", nil, "")
	if err != nil {
		return nil, err
	}
	var roles []guildRole
	return roles, json.Unmarshal(raw, &roles)
}

func (s *service) fetchChannels(ctx context.Context, guildID string) ([]guildChannel, error) {
	raw, _, err := s.discord.do(ctx, "GET", "/guilds/"+guildID+"/channels", nil, "")
	if err != nil {
		return nil, err
	}
	var chans []guildChannel
	return chans, json.Unmarshal(raw, &chans)
}

func validateStructure(spec structureSpec) error {
	roleNames := map[string]bool{}
	for _, r := range spec.Roles {
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("role with empty name")
		}
		if roleNames[r.Name] {
			return fmt.Errorf("duplicate role name %q", r.Name)
		}
		roleNames[r.Name] = true
		if _, err := permissionsValue(r.PermissionNames); err != nil {
			return fmt.Errorf("role %q: %w", r.Name, err)
		}
	}
	roleNames["@everyone"] = true // always exists; overwrites may target it
	checkChannel := func(c channelSpec) error {
		if strings.TrimSpace(c.Name) == "" {
			return fmt.Errorf("channel with empty name")
		}
		if _, ok := channelTypes[c.Type]; !ok || c.Type == "category" {
			return fmt.Errorf("channel %q: unknown type %q", c.Name, c.Type)
		}
		for _, ow := range c.Overwrites {
			if !roleNames[ow.Role] {
				return fmt.Errorf("channel %q: overwrite for unknown role %q", c.Name, ow.Role)
			}
			if _, err := permissionsValue(ow.Allow); err != nil {
				return err
			}
			if _, err := permissionsValue(ow.Deny); err != nil {
				return err
			}
		}
		return nil
	}
	for _, cat := range spec.Categories {
		if strings.TrimSpace(cat.Name) == "" {
			return fmt.Errorf("category with empty name")
		}
		for _, ow := range cat.Overwrites {
			if !roleNames[ow.Role] {
				return fmt.Errorf("category %q: overwrite for unknown role %q", cat.Name, ow.Role)
			}
		}
		for _, c := range cat.Channels {
			if err := checkChannel(c); err != nil {
				return err
			}
		}
	}
	for _, c := range spec.Channels {
		if err := checkChannel(c); err != nil {
			return err
		}
	}
	return nil
}

// structure diffs (apply=false) or applies (apply=true) the spec.
// unknown role names in overwrites fail validation before any mutation.
func (s *service) structure(ctx context.Context, a args, apply bool) (any, int, error) {
	guildID, err := a.id("guild_id")
	if err != nil {
		return nil, 400, err
	}
	rawSpec, ok := a["structure"]
	if !ok {
		return nil, 400, &apiError{400, "structure object required"}
	}
	specBytes, _ := json.Marshal(rawSpec)
	var spec structureSpec
	if err := json.Unmarshal(specBytes, &spec); err != nil {
		return nil, 400, &apiError{400, "structure: " + err.Error()}
	}
	if err := validateStructure(spec); err != nil {
		return nil, 400, &apiError{400, err.Error()}
	}
	reason := a.str("reason")
	if reason == "" {
		reason = "casu-discord-admin apply_structure"
	}

	roles, err := s.fetchRoles(ctx, guildID)
	if err != nil {
		return nil, 502, err
	}
	channels, err := s.fetchChannels(ctx, guildID)
	if err != nil {
		return nil, 502, err
	}
	roleByName := map[string]guildRole{}
	for _, r := range roles {
		roleByName[r.Name] = r
	}
	roleID := func(name string) (string, bool) {
		if name == "@everyone" {
			return guildID, true // @everyone role id == guild id
		}
		r, ok := roleByName[name]
		return r.ID, ok
	}

	var plan []planEntry
	applied := []string{}
	fail := func(err error) (any, int, error) {
		return map[string]any{
			"dry_run": !apply, "plan": plan, "applied": applied,
			"error": err.Error(),
		}, 502, nil
	}

	// roles first: overwrites resolve against them.
	for _, rs := range spec.Roles {
		wantPerms, _ := permissionsValue(rs.PermissionNames)
		existing, exists := roleByName[rs.Name]
		if !exists {
			plan = append(plan, planEntry{"create", "role", rs.Name, ""})
			if apply {
				raw, _, err := s.discord.do(ctx, "POST", "/guilds/"+guildID+"/roles",
					map[string]any{
						"name": rs.Name, "color": rs.Color, "hoist": rs.Hoist,
						"mentionable": rs.Mentionable,
						"permissions": strconv.FormatUint(wantPerms, 10),
					}, reason)
				if err != nil {
					return fail(err)
				}
				var created guildRole
				json.Unmarshal(raw, &created)
				roleByName[rs.Name] = created
				applied = append(applied, "created role "+rs.Name)
			}
			continue
		}
		if parsePermissionsString(existing.Permissions) != wantPerms ||
			existing.Color != rs.Color || existing.Hoist != rs.Hoist ||
			existing.Mentionable != rs.Mentionable {
			plan = append(plan, planEntry{"update", "role", rs.Name,
				"permissions/color/hoist/mentionable differ"})
			if apply {
				_, _, err := s.discord.do(ctx, "PATCH",
					"/guilds/"+guildID+"/roles/"+existing.ID,
					map[string]any{
						"name": rs.Name, "color": rs.Color, "hoist": rs.Hoist,
						"mentionable": rs.Mentionable,
						"permissions": strconv.FormatUint(wantPerms, 10),
					}, reason)
				if err != nil {
					return fail(err)
				}
				applied = append(applied, "updated role "+rs.Name)
			}
		} else {
			plan = append(plan, planEntry{"noop", "role", rs.Name, ""})
		}
	}

	chanByKey := map[string]guildChannel{} // parentName|type|name
	catNameByID := map[string]string{}
	for _, c := range channels {
		if c.Type == channelTypes["category"] {
			catNameByID[c.ID] = c.Name
		}
	}
	for _, c := range channels {
		chanByKey[catNameByID[c.ParentID]+"|"+strconv.Itoa(c.Type)+"|"+c.Name] = c
	}
	seenChannels := map[string]bool{}

	applyOverwrites := func(ch guildChannel, ows []overwriteSpec, label string) error {
		for _, ow := range ows {
			allow, _ := permissionsValue(ow.Allow)
			deny, _ := permissionsValue(ow.Deny)
			targetID, known := roleID(ow.Role)
			if !known {
				// role is being created in this same apply (dry-run), or
				// validation already guaranteed it exists in the spec.
				plan = append(plan, planEntry{"create", "overwrite",
					label + " / " + ow.Role, "role created by this apply"})
				continue
			}
			current := false
			for _, existing := range ch.Overwrites {
				if existing.ID == targetID && existing.Type == 0 &&
					parsePermissionsString(existing.Allow) == allow &&
					parsePermissionsString(existing.Deny) == deny {
					current = true
				}
			}
			if current {
				plan = append(plan, planEntry{"noop", "overwrite", label + " / " + ow.Role, ""})
				continue
			}
			plan = append(plan, planEntry{"update", "overwrite", label + " / " + ow.Role, ""})
			if apply {
				_, _, err := s.discord.do(ctx, "PUT",
					"/channels/"+ch.ID+"/permissions/"+targetID,
					map[string]any{
						"type":  0,
						"allow": strconv.FormatUint(allow, 10),
						"deny":  strconv.FormatUint(deny, 10),
					}, reason)
				if err != nil {
					return err
				}
				applied = append(applied, "set overwrite "+label+" / "+ow.Role)
			}
		}
		return nil
	}

	ensureChannel := func(cs channelSpec, parentName, parentID string) error {
		typeID := channelTypes[cs.Type]
		key := parentName + "|" + strconv.Itoa(typeID) + "|" + cs.Name
		seenChannels[key] = true
		existing, exists := chanByKey[key]
		if !exists {
			plan = append(plan, planEntry{"create", "channel", cs.Name,
				"in " + parentLabel(parentName)})
			if !apply {
				for _, ow := range cs.Overwrites {
					plan = append(plan, planEntry{"create", "overwrite",
						cs.Name + " / " + ow.Role, "channel created by this apply"})
				}
				return nil
			}
			body := map[string]any{
				"name": cs.Name, "type": typeID, "position": cs.Position,
			}
			if cs.Topic != "" {
				body["topic"] = cs.Topic
			}
			if parentID != "" {
				body["parent_id"] = parentID
			}
			if cs.NSFW {
				body["nsfw"] = true
			}
			if cs.Slowmode > 0 {
				body["rate_limit_per_user"] = cs.Slowmode
			}
			raw, _, err := s.discord.do(ctx, "POST", "/guilds/"+guildID+"/channels", body, reason)
			if err != nil {
				return err
			}
			var created guildChannel
			json.Unmarshal(raw, &created)
			chanByKey[key] = created
			applied = append(applied, "created channel "+cs.Name)
			return applyOverwrites(created, cs.Overwrites, cs.Name)
		}
		needsUpdate := existing.Topic != cs.Topic || existing.NSFW != cs.NSFW ||
			existing.Slowmode != cs.Slowmode ||
			(parentID != "" && existing.ParentID != parentID)
		if needsUpdate {
			plan = append(plan, planEntry{"update", "channel", cs.Name,
				"topic/nsfw/slowmode/parent differ"})
			if apply {
				body := map[string]any{
					"name": cs.Name, "topic": cs.Topic, "nsfw": cs.NSFW,
					"rate_limit_per_user": cs.Slowmode,
				}
				if parentID != "" {
					body["parent_id"] = parentID
				}
				_, _, err := s.discord.do(ctx, "PATCH", "/channels/"+existing.ID, body, reason)
				if err != nil {
					return err
				}
				applied = append(applied, "updated channel "+cs.Name)
			}
		} else {
			plan = append(plan, planEntry{"noop", "channel", cs.Name, ""})
		}
		return applyOverwrites(existing, cs.Overwrites, cs.Name)
	}

	for _, cat := range spec.Categories {
		key := "|" + strconv.Itoa(channelTypes["category"]) + "|" + cat.Name
		seenChannels[key] = true
		existing, exists := chanByKey[key]
		parentID := ""
		if !exists {
			plan = append(plan, planEntry{"create", "category", cat.Name, ""})
			if apply {
				raw, _, err := s.discord.do(ctx, "POST", "/guilds/"+guildID+"/channels",
					map[string]any{
						"name": cat.Name, "type": channelTypes["category"],
						"position": cat.Position,
					}, reason)
				if err != nil {
					return fail(err)
				}
				json.Unmarshal(raw, &existing)
				chanByKey[key] = existing
				applied = append(applied, "created category "+cat.Name)
			}
		} else {
			plan = append(plan, planEntry{"noop", "category", cat.Name, ""})
		}
		if exists || apply {
			parentID = existing.ID
			if err := applyOverwrites(existing, cat.Overwrites, cat.Name); err != nil {
				return fail(err)
			}
		} else {
			for _, ow := range cat.Overwrites {
				plan = append(plan, planEntry{"create", "overwrite",
					cat.Name + " / " + ow.Role, "category created by this apply"})
			}
		}
		for _, cs := range cat.Channels {
			if err := ensureChannel(cs, cat.Name, parentID); err != nil {
				return fail(err)
			}
		}
	}
	for _, cs := range spec.Channels {
		if err := ensureChannel(cs, "", ""); err != nil {
			return fail(err)
		}
	}

	// orphans: reported, never deleted.
	specRoles := map[string]bool{}
	for _, rs := range spec.Roles {
		specRoles[rs.Name] = true
	}
	for _, r := range roles {
		if r.ID == guildID || r.Managed || specRoles[r.Name] {
			continue
		}
		plan = append(plan, planEntry{"orphan", "role", r.Name,
			"in guild, not in structure — left untouched"})
	}
	for _, c := range channels {
		key := catNameByID[c.ParentID] + "|" + strconv.Itoa(c.Type) + "|" + c.Name
		if c.Type == channelTypes["category"] {
			key = "|" + strconv.Itoa(c.Type) + "|" + c.Name
		}
		if !seenChannels[key] {
			plan = append(plan, planEntry{"orphan", "channel", c.Name,
				"in guild, not in structure — left untouched"})
		}
	}
	sort.SliceStable(plan, func(i, j int) bool { return plan[i].Action == "orphan" && plan[j].Action != "orphan" })

	counts := map[string]int{}
	for _, p := range plan {
		counts[p.Action]++
	}
	return map[string]any{
		"dry_run": !apply, "structure": spec.Name, "guild_id": guildID,
		"counts": counts, "plan": plan, "applied": applied,
	}, 200, nil
}

func parentLabel(name string) string {
	if name == "" {
		return "(no category)"
	}
	return name
}
