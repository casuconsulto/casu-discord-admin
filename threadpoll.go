package main

// private config thread surface (CONTROL-SPEC.md phase 1): private
// thread (type 12) under back-room #bot-log, one per gated user,
// polled every CONTROL_POLL_SECS over rest — zero privileged intents.
// cursor + seen message ids persist mode-600; replies post before the
// cursor advances, command ids (message ids) dedupe re-execution.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
)

const configThreadOpening = "keyword config. i check here every couple minutes, so replies lag a bit — that's normal, not broken. mention me with the command (`@tacitus help`) — discord hides unmentioned message text from me until the Message Content Intent is enabled for the tacitus app. `help` for verbs. config commands need a role at or above mine, checked per command. everything here is audit-logged. `ask tacitus <text>` reaches tacitus-the-agent via bidipoqo — slow lane, labeled reply. `chat <text>` is the llm dialogue layer: it only proposes keyword commands, you `confirm` to execute; `chat on` routes freeform text here to it. oz-related dialogue is token-gated (`token casu_tok_...` in this thread only; i delete the message)."

// openConfigThread creates or reopens (unarchives) the caller's thread.
func (c *controlCore) openConfigThread(ctx context.Context, inv invoker) (string, bool, error) {
	c.mu.Lock()
	reg, exists := c.state.Threads[inv.userID]
	c.mu.Unlock()
	if exists && reg.ThreadID != "" {
		// unarchive if needed; history persists.
		_, _, err := c.svc.discord.do(ctx, "PATCH", "/channels/"+reg.ThreadID,
			map[string]any{"archived": false}, c.reason(inv))
		if err == nil {
			return reg.ThreadID, false, nil
		}
		// thread gone (deleted): fall through and recreate.
	}
	name := "config-" + inv.username
	if inv.username == "" {
		name = "config-" + inv.userID
	}
	raw, _, err := c.svc.discord.do(ctx, "POST",
		"/channels/"+c.cfg.botLogID+"/threads",
		map[string]any{
			"name": name, "type": 12, // private thread
			"auto_archive_duration": 1440, "invitable": false,
		}, c.reason(inv))
	if err != nil {
		return "", false, err
	}
	var th struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &th); err != nil || th.ID == "" {
		return "", false, fmt.Errorf("thread create returned no id")
	}
	if _, _, err := c.svc.discord.do(ctx, "PUT",
		"/channels/"+th.ID+"/thread-members/"+inv.userID, nil, c.reason(inv)); err != nil {
		return "", false, err
	}
	// seed cursor at the opening message so the poller never replays it.
	cursor := "0"
	if raw, _, err := c.svc.discord.do(ctx, "POST", "/channels/"+th.ID+"/messages",
		map[string]any{"content": configThreadOpening}, ""); err == nil {
		var msg struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &msg) == nil && msg.ID != "" {
			cursor = msg.ID
		}
	}
	c.mu.Lock()
	c.state.Threads[inv.userID] = &threadReg{
		ThreadID: th.ID, Cursor: cursor, Seen: map[string]bool{}}
	c.saveStateLocked()
	c.mu.Unlock()
	return th.ID, true, nil
}

type threadMessage struct {
	ID      string `json:"id"`
	Type    int    `json:"type"`
	Content string `json:"content"`
	Author  struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Bot      bool   `json:"bot"`
	} `json:"author"`
	Member *struct {
		Roles []string `json:"roles"`
	} `json:"member"`
	Attachments []struct {
		ID string `json:"id"`
	} `json:"attachments"`
}

// empty-content diagnostic (dec 19 2026): without the MESSAGE_CONTENT
// privileged intent, discord rest redacts message content to "" for
// everyone except mentions/dms/own messages — keyword commands were
// silently marked seen with no reply and no audit. never again: an
// empty-content human message gets a diagnostic reply (rate-limited
// per thread so spam can't loop it) and an audit entry every time.
const emptyContentDiagCooldown = 10 * time.Minute

const emptyContentDiag = "i can't see that message's text. discord redacts message content for me unless you mention me, because the Message Content Intent is off for the tacitus app. workaround: `@tacitus help` (mention me, then the command). permanent fix: discord developer portal > tacitus app > Bot > Privileged Gateway Intents > Message Content Intent on. nothing executed."

const attachmentOnlyDiag = "that message has no text i can read (attachment-only, or content redacted — see below). commands are text: `@tacitus help`. if you did send text, discord is redacting it because the Message Content Intent is off for the tacitus app; mentioning me makes it visible, or enable the intent in the developer portal (tacitus app > Bot > Privileged Gateway Intents). nothing executed."

// stripBotMention removes a leading @tacitus mention (discord
// <@id>/<@!id> form, or literal @tacitus) plus an optional : or ,
// separator, repeatedly, so "@tacitus help" parses as "help".
func stripBotMention(s, appID string) string {
	s = strings.TrimSpace(s)
	for {
		rest := ""
		switch {
		case appID != "" && strings.HasPrefix(s, "<@"+appID+">"):
			rest = s[len("<@"+appID+">"):]
		case appID != "" && strings.HasPrefix(s, "<@!"+appID+">"):
			rest = s[len("<@!"+appID+">"):]
		case len(s) >= len("@tacitus") &&
			strings.EqualFold(s[:len("@tacitus")], "@tacitus") &&
			(len(s) == len("@tacitus") || s[len("@tacitus")] == ' ' ||
				s[len("@tacitus")] == '\t' || s[len("@tacitus")] == ':' ||
				s[len("@tacitus")] == ','):
			rest = s[len("@tacitus"):]
		default:
			return s
		}
		rest = strings.TrimSpace(rest)
		rest = strings.TrimPrefix(rest, ":")
		rest = strings.TrimPrefix(rest, ",")
		s = strings.TrimSpace(rest)
	}
}

// handleEmptyContent audits an empty-content human message and, at
// most once per cooldown window per thread, posts the diagnostic.
func (c *controlCore) handleEmptyContent(ctx context.Context, uid string, reg *threadReg, m threadMessage, inv invoker) error {
	now := time.Now()
	c.mu.Lock()
	last := int64(0)
	if r := c.state.Threads[uid]; r != nil {
		last = r.LastEmptyDiag
	}
	c.mu.Unlock()
	if last != 0 && now.Unix()-last < int64(emptyContentDiagCooldown/time.Second) {
		c.audit(inv, "empty-content", "message "+m.ID+" (diagnostic rate-limited)", 200, false)
		return nil
	}
	diag := emptyContentDiag
	if len(m.Attachments) > 0 {
		diag = attachmentOnlyDiag
	}
	if _, _, err := c.svc.discord.do(ctx, "POST",
		"/channels/"+reg.ThreadID+"/messages",
		map[string]any{"content": diag}, ""); err != nil {
		return err // cursor not advanced; retry next poll
	}
	c.mu.Lock()
	if r := c.state.Threads[uid]; r != nil {
		r.LastEmptyDiag = now.Unix()
		c.saveStateLocked()
	}
	c.mu.Unlock()
	c.audit(inv, "empty-content", "message "+m.ID, 200, false)
	return nil
}

// pollThreadsOnce processes new messages in every registered thread.
// returns commands executed.
func (c *controlCore) pollThreadsOnce(ctx context.Context) (int, error) {
	c.mu.Lock()
	regs := map[string]*threadReg{}
	for uid, reg := range c.state.Threads {
		cp := *reg
		regs[uid] = &cp
	}
	c.mu.Unlock()

	executed := 0
	for uid, reg := range regs {
		path := "/channels/" + reg.ThreadID + "/messages?limit=50"
		if reg.Cursor != "" && reg.Cursor != "0" {
			path += "&after=" + reg.Cursor
		}
		raw, _, err := c.svc.discord.do(ctx, "GET", path, nil, "")
		if err != nil {
			return executed, err
		}
		var msgs []threadMessage
		if err := json.Unmarshal(raw, &msgs); err != nil {
			return executed, err
		}
		sort.Slice(msgs, func(i, j int) bool {
			a, _ := strconv.ParseUint(msgs[i].ID, 10, 64)
			b, _ := strconv.ParseUint(msgs[j].ID, 10, 64)
			return a < b
		})
		for _, m := range msgs {
			if m.Author.ID == c.cfg.appID || m.Author.Bot || m.Type != 0 {
				c.advanceCursor(uid, m.ID)
				continue
			}
			c.mu.Lock()
			seen := c.state.Threads[uid] != nil && c.state.Threads[uid].Seen[m.ID]
			c.mu.Unlock()
			if seen {
				c.advanceCursor(uid, m.ID)
				continue
			}
			inv := invoker{
				userID: m.Author.ID, username: m.Author.Username,
				surface: "thread", channelID: reg.ThreadID, msgID: m.ID,
			}
			if m.Member != nil {
				inv.roleIDs = m.Member.Roles
			} else {
				// message payloads don't always carry member roles;
				// fetch the member (single-member get).
				inv.roleIDs = c.fetchMemberRoles(ctx, m.Author.ID)
			}
			if strings.TrimSpace(m.Content) == "" {
				// content redacted (no MESSAGE_CONTENT intent) or
				// attachment-only: diagnose + audit, never silent seen.
				if err := c.handleEmptyContent(ctx, uid, reg, m, inv); err != nil {
					return executed, err
				}
			}
			for _, line := range strings.Split(m.Content, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				res := c.execute(ctx, inv, line, false)
				executed++
				if res.reply == "" {
					continue // faithful silence (np idle)
				}
				if _, _, err := c.svc.discord.do(ctx, "POST",
					"/channels/"+reg.ThreadID+"/messages",
					map[string]any{"content": truncateRunes(res.reply, 2000)}, ""); err != nil {
					return executed, err
				}
			}
			c.mu.Lock()
			if r := c.state.Threads[uid]; r != nil {
				if r.Seen == nil {
					r.Seen = map[string]bool{}
				}
				r.Seen[m.ID] = true
				r.Cursor = m.ID
				c.saveStateLocked()
			}
			c.mu.Unlock()
		}
	}
	c.mu.Lock()
	c.lastPoll = time.Now()
	c.mu.Unlock()
	return executed, nil
}

func (c *controlCore) advanceCursor(uid, msgID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.state.Threads[uid]; r != nil {
		r.Cursor = msgID
		c.saveStateLocked()
	}
}

func (c *controlCore) fetchMemberRoles(ctx context.Context, userID string) []string {
	raw, _, err := c.svc.discord.do(ctx, "GET",
		"/guilds/"+c.cfg.guildID+"/members/"+userID, nil, "")
	if err != nil {
		return nil
	}
	var m struct {
		Roles []string `json:"roles"`
	}
	_ = json.Unmarshal(raw, &m)
	return m.Roles
}

func (c *controlCore) threadPollLoop() {
	interval := time.Duration(c.cfg.pollSecs) * time.Second
	for {
		time.Sleep(interval)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		if _, err := c.pollThreadsOnce(ctx); err != nil {
			log.Printf("control: thread poll failed (will retry): %v", err)
		}
		cancel()
	}
}
