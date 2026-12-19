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
