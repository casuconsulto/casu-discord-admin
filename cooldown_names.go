package main

// cooldown list name resolution (oz dec 19 2026): raw ids are hard
// to parse — "user 1088151667297497218" tells nobody anything.
// resolve to "Ghosty (just_dj49, 1088151667297497218)" /
// "#bot-commands (id)", cached 10m, raw-id fallback when the lookup
// fails (user left, channel deleted).

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

type nameCacheEntry struct {
	label string
	at    time.Time
}

var (
	nameCacheMu sync.Mutex
	nameCache   = map[string]nameCacheEntry{}
)

const nameCacheTTL = 10 * time.Minute

func cachedName(key string) (string, bool) {
	nameCacheMu.Lock()
	defer nameCacheMu.Unlock()
	e, ok := nameCache[key]
	if !ok || time.Since(e.at) > nameCacheTTL {
		return "", false
	}
	return e.label, true
}

func storeName(key, label string) {
	nameCacheMu.Lock()
	defer nameCacheMu.Unlock()
	nameCache[key] = nameCacheEntry{label, time.Now()}
}

// formatUserLabel / formatChannelLabel are pure for tests.
func formatUserLabel(id, nick, globalName, username string) string {
	display := nick
	if display == "" {
		display = globalName
	}
	if display == "" {
		display = username
	}
	if display == "" {
		return "user " + id
	}
	if username != "" && username != display {
		return fmt.Sprintf("%s (%s, %s)", display, username, id)
	}
	return fmt.Sprintf("%s (%s)", display, id)
}

func formatChannelLabel(id, name string) string {
	if name == "" {
		return "channel " + id
	}
	return fmt.Sprintf("#%s (%s)", name, id)
}

// subjectLabel resolves a cooldown scope+subject to a human label.
func (c *controlCore) subjectLabel(ctx context.Context, scope, subject string) string {
	key := scope + ":" + subject
	if label, ok := cachedName(key); ok {
		return label
	}
	label := ""
	switch scope {
	case "user":
		raw, _, err := c.svc.discord.do(ctx, "GET",
			"/guilds/"+c.cfg.guildID+"/members/"+subject, nil, "")
		if err == nil {
			var m struct {
				Nick string `json:"nick"`
				User struct {
					Username   string `json:"username"`
					GlobalName string `json:"global_name"`
				} `json:"user"`
			}
			if json.Unmarshal(raw, &m) == nil {
				label = formatUserLabel(subject, m.Nick, m.User.GlobalName, m.User.Username)
			}
		}
		if label == "" {
			label = formatUserLabel(subject, "", "", "")
		}
	case "channel":
		raw, _, err := c.svc.discord.do(ctx, "GET", "/channels/"+subject, nil, "")
		if err == nil {
			var ch struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(raw, &ch) == nil {
				label = formatChannelLabel(subject, ch.Name)
			}
		}
		if label == "" {
			label = formatChannelLabel(subject, "")
		}
	default:
		label = scope + " " + subject
	}
	storeName(key, label)
	return label
}

// --- input-side resolution (oz dec 19 2026) -------------------------------
// cooldown set/revoke/reset accept <@id> mentions (slash user picker
// reconstructs to that), bare username, global/display name, nick,
// #channel-name or bare channel name — case-insensitive. ambiguous
// lists candidates, never picks; unknown is a plain error.

type memberInfo struct {
	ID, Username, GlobalName, Nick string
}

func (m memberInfo) label() string {
	return formatUserLabel(m.ID, m.Nick, m.GlobalName, m.Username)
}

// matchMembers pure: exact case-insensitive match on any name form.
func matchMembers(members []memberInfo, query string) []memberInfo {
	q := strings.ToLower(strings.TrimPrefix(query, "@"))
	var out []memberInfo
	for _, m := range members {
		for _, name := range []string{m.Username, m.GlobalName, m.Nick} {
			if name != "" && strings.ToLower(name) == q {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

func matchChannels(chans []guildChannel, query string) []guildChannel {
	q := strings.ToLower(strings.TrimPrefix(query, "#"))
	var out []guildChannel
	for _, ch := range chans {
		if strings.ToLower(ch.Name) == q {
			out = append(out, ch)
		}
	}
	return out
}

func (c *controlCore) fetchMembers(ctx context.Context) ([]memberInfo, error) {
	raw, _, err := c.svc.discord.do(ctx, "GET",
		"/guilds/"+c.cfg.guildID+"/members?limit=1000", nil, "")
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Nick string `json:"nick"`
		User struct {
			ID         string `json:"id"`
			Username   string `json:"username"`
			GlobalName string `json:"global_name"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := make([]memberInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, memberInfo{r.User.ID, r.User.Username,
			r.User.GlobalName, r.Nick})
	}
	return out, nil
}

// resolveSubjectName resolves one bare name token. returns scope,
// subject id, or an error string for the user (ambiguous/unknown).
func resolveFromLists(members []memberInfo, chans []guildChannel, query string) (string, string, string) {
	if strings.HasPrefix(query, "#") {
		hits := matchChannels(chans, query)
		switch len(hits) {
		case 1:
			return "channel", hits[0].ID, ""
		case 0:
			return "", "", fmt.Sprintf("cooldown: no channel named %q", query)
		default:
			var labels []string
			for _, h := range hits {
				labels = append(labels, formatChannelLabel(h.ID, h.Name))
			}
			return "", "", "cooldown: ambiguous " + query + " — " +
				strings.Join(labels, ", ") + "; use <#id>"
		}
	}
	userHits := matchMembers(members, query)
	chanHits := matchChannels(chans, query)
	total := len(userHits) + len(chanHits)
	switch {
	case total == 1 && len(userHits) == 1:
		return "user", userHits[0].ID, ""
	case total == 1:
		return "channel", chanHits[0].ID, ""
	case total == 0:
		return "", "", fmt.Sprintf(
			"cooldown: no user or channel named %q (try <@user>, username, or #channel)", query)
	default:
		var labels []string
		for _, h := range userHits {
			labels = append(labels, h.label())
		}
		for _, h := range chanHits {
			labels = append(labels, formatChannelLabel(h.ID, h.Name))
		}
		return "", "", "cooldown: ambiguous " + query + " — " +
			strings.Join(labels, ", ") + "; use a mention"
	}
}
