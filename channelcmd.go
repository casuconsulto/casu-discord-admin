package main

// any-channel keyword commands (oz dec 19 2026: "i should be able
// to run commands in any channel"). gateway MESSAGE_CREATE in any
// casuconsulto guild channel (config threads keep their own path):
//
//   - @tacitus <verb> ... explicit form, errors replied (gated only)
//   - bare <verb> ... only when the whole message strictly parses
//     as a valid command; ordinary chatter that merely starts with
//     a verb word ("status of the build?") stays silent
//   - non-gated users: silence in public channels (no denial spam),
//     audit throttled to 1/min/user; config thread keeps explicit
//     denials
//   - chat/ask/model/token/close stay config-thread only, said
//     plainly to gated users who try them in public
//   - destructive confirm flow is same-channel, same-user, 120s
//     (pending key includes channel for channel/thread surfaces)
//   - replies post in the same channel, mentions never ping
//
// dedupe: gateway-only surface (poller covers config threads), but
// resume replays can redeliver; in-flight claim by channel+message
// id makes redelivery a no-op while processing, and a short
// seen-window covers replay-after-completion.

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"
)

// privateVerbs never run in public channels.
var privateVerbs = map[string]bool{
	"chat": true, "ask tacitus": true, "model": true,
	"token": true, "close": true,
}

func pendingKey(inv invoker) string {
	if inv.surface == "channel" || inv.surface == "thread" {
		return inv.userID + "|" + inv.surface + "|" + inv.channelID
	}
	return inv.userID + "|" + inv.surface
}

func isChannelArg(s string) bool {
	if strings.HasPrefix(s, "<#") && strings.HasSuffix(s, ">") && len(s) > 3 {
		return true
	}
	// bare channel name: one token, no sentence punctuation
	return s != "" && !strings.ContainsAny(s, "?!.,;:")
}

func isUserArg(s string) bool {
	if strings.HasPrefix(s, "<@") && strings.HasSuffix(s, ">") {
		return true
	}
	return s != "" && !strings.ContainsAny(s, "?!.,;:")
}

func oneOf(s string, opts ...string) bool {
	for _, o := range opts {
		if strings.EqualFold(s, o) {
			return true
		}
	}
	return false
}

// validPublicGrammar: strict full-message shape per verb. this is
// the chatter filter for bare commands — args must look like args,
// not like a sentence. resolution errors (no such channel) still
// reply from execute; shape errors stay silent when bare.
func validPublicGrammar(verb string, rest []string) bool {
	switch verb {
	case "help", "commands":
		if len(rest) == 0 {
			return true
		}
		if len(rest) <= 2 {
			_, _, ok := lookupVerb(rest)
			return ok
		}
		return false
	case "status", "config":
		return len(rest) == 0
	case "lock", "unlock":
		return len(rest) == 1 && isChannelArg(rest[0])
	case "hail":
		return len(rest) == 1 && oneOf(rest[0], "on", "off")
	case "hail text":
		return len(rest) >= 1 && strings.Contains(strings.Join(rest, " "), "{user}")
	case "feed":
		return len(rest) == 2 && oneOf(rest[0], "blog", "gitlog") &&
			oneOf(rest[1], "on", "off")
	case "slowmode":
		if len(rest) != 2 || !isChannelArg(rest[0]) {
			return false
		}
		n, err := strconv.Atoi(rest[1])
		return err == nil && n >= 0 && n <= 21600
	case "topic":
		return len(rest) >= 2 && isChannelArg(rest[0])
	case "role color":
		return len(rest) == 2 && isUserArg(rest[0]) &&
			len(strings.TrimPrefix(rest[1], "#")) == 6
	case "role name":
		return len(rest) >= 2 && isUserArg(rest[0])
	case "plug":
		return len(rest) == 0 || (len(rest) == 1 && oneOf(rest[0], "list")) ||
			(len(rest) >= 1 && oneOf(rest[0], "commands") && len(rest) <= 3)
	case "throttle":
		if len(rest) == 0 {
			return true
		}
		switch strings.ToLower(rest[0]) {
		case "summary":
			return len(rest) == 1
		case "set":
			return len(rest) == 4
		case "toggle", "reset":
			return len(rest) == 2
		default:
			return len(rest) == 1 && !strings.ContainsAny(rest[0], "?!.,;:")
		}
	case "remind":
		return len(rest) >= 1 // remind <text> is command-shaped by nature
	case "say":
		return len(rest) >= 1
	case "url":
		if len(rest) == 0 {
			return true
		}
		return oneOf(rest[0], "rand", "find", "list", "info") && len(rest) <= 3
	case "excuse", "success":
		return len(rest) == 0 || (oneOf(rest[0], "add") && len(rest) >= 2)
	case "mu":
		if len(rest) == 0 {
			return true
		}
		switch strings.ToLower(rest[0]) {
		case "status", "ai-kill", "purge-seed":
			return len(rest) == 1
		case "ai":
			return len(rest) == 3 && isChannelArg(rest[1]) && oneOf(rest[2], "on", "off")
		case "ai-absurd":
			if len(rest) != 3 || !isChannelArg(rest[1]) {
				return false
			}
			n, err := strconv.Atoi(rest[2])
			return err == nil && n >= 0 && n <= 3
		case "purge":
			return len(rest) == 2 || (len(rest) == 3 &&
				oneOf(rest[2], "urls", "karma", "optout", "all"))
		}
		return false
	case "acl":
		return len(rest) == 0 ||
			(len(rest) == 2 && oneOf(rest[0], "get") && isUserArg(rest[1])) ||
			(len(rest) == 1 && strings.HasPrefix(rest[0], "<@"))
	case "poll":
		if len(rest) >= 1 && oneOf(rest[0], "results") {
			return len(rest) == 3 && isChannelArg(rest[1])
		}
		return len(rest) >= 3
	case "art":
		return len(rest) >= 2 && oneOf(rest[0], "hide", "unhide")
	case "votes":
		return len(rest) == 1 && isUserArg(rest[0])
	case "cooldown":
		if len(rest) == 0 {
			return true
		}
		switch strings.ToLower(rest[0]) {
		case "list":
			return len(rest) == 1
		case "set":
			return len(rest) == 3 || len(rest) == 4
		case "revoke", "reset":
			return len(rest) == 2 || len(rest) == 3
		}
		return false
	case "np":
		return len(rest) == 0 || (len(rest) == 1 && oneOf(rest[0], "link"))
	}
	return false
}

type publicParse struct {
	verb      verbDef
	rest      []string
	mentioned bool
	private   bool
	confirm   bool // confirm/decline keyword
	ok        bool // strictly valid public command
}

// parsePublicCommand classifies a channel message. ok=false means
// chatter (or unknown verb): caller stays silent unless mentioned.
func (c *controlCore) parsePublicCommand(content string) publicParse {
	if strings.Contains(content, "\n") {
		return publicParse{} // commands are one line in public
	}
	mentioned := stripBotMention(content, c.cfg.appID) != strings.TrimSpace(content)
	input := normalizeMirrorInput(stripBotMention(content, c.cfg.appID))
	toks := tokenize(input)
	if len(toks) == 0 {
		return publicParse{mentioned: mentioned}
	}
	if len(toks) == 1 && oneOf(toks[0], "confirm", "decline") {
		return publicParse{mentioned: mentioned, confirm: true, ok: true}
	}
	verb, rest, found := lookupVerb(toks)
	if !found {
		return publicParse{mentioned: mentioned}
	}
	p := publicParse{verb: verb, rest: rest, mentioned: mentioned,
		private: privateVerbs[verb.name]}
	if p.private {
		// attempted private verb: gated caller gets told plainly.
		// bare "chat ..." chatter risk is real, so bare private
		// only counts when it looks like the verb's grammar head:
		// chat on|off|status, model [x], token ..., ask tacitus ...
		p.ok = mentioned || privateAttemptShape(verb.name, rest)
		return p
	}
	p.ok = validPublicGrammar(verb.name, rest)
	return p
}

func privateAttemptShape(verb string, rest []string) bool {
	switch verb {
	case "chat":
		return len(rest) == 1 && oneOf(rest[0], "on", "off", "status")
	case "model":
		return len(rest) <= 1
	case "token":
		return len(rest) >= 1
	case "ask tacitus":
		return len(rest) >= 1
	case "close":
		return len(rest) == 0
	}
	return false
}

// processChannelMessage runs one any-channel gateway message.
// silence is the default: chatter, non-gated, and shape-invalid
// bare commands produce no reply.
func (c *controlCore) processChannelMessage(ctx context.Context, m gatewayMessage) {
	if m.Type != 0 || strings.TrimSpace(m.Content) == "" {
		return
	}
	p := c.parsePublicCommand(m.Content)
	if !p.ok && !p.mentioned {
		return // chatter
	}
	inv := invoker{
		userID: m.Author.ID, username: m.Author.Username,
		surface: "channel", channelID: m.ChannelID, msgID: m.ID,
	}
	if m.Member != nil {
		inv.roleIDs = m.Member.Roles
	} else {
		inv.roleIDs = c.fetchMemberRoles(ctx, m.Author.ID)
	}
	// dedupe redelivery (resume replay): claim channel+message.
	claim := "chan|" + m.ChannelID + "|" + m.ID
	c.mu.Lock()
	if c.processing == nil {
		c.processing = map[string]bool{}
	}
	if c.processing[claim] {
		c.mu.Unlock()
		return
	}
	c.processing[claim] = true
	c.mu.Unlock()
	defer func() {
		// keep the claim briefly so replay-after-completion is a
		// no-op too; pruned opportunistically by size.
		time.AfterFunc(5*time.Minute, func() {
			c.mu.Lock()
			delete(c.processing, claim)
			c.mu.Unlock()
		})
	}()

	gated, err := c.gateOK(ctx, inv)
	if err != nil || !gated {
		// silent in public, audited throttled 1/min/user.
		c.mu.Lock()
		if c.lastPublicDenial == nil {
			c.lastPublicDenial = map[string]time.Time{}
		}
		throttled := time.Since(c.lastPublicDenial[inv.userID]) < time.Minute
		if !throttled {
			c.lastPublicDenial[inv.userID] = time.Now()
		}
		c.mu.Unlock()
		if !throttled {
			verbName := p.verb.name
			if verbName == "" {
				verbName = "unknown"
			}
			c.audit(inv, verbName+":public-denied",
				redactTokenMaterial(m.Content), 403, false)
		}
		return
	}
	if p.confirm {
		// bare confirm/decline only acts with a pending in THIS
		// channel; otherwise it's chatter. mentioned gets the
		// explicit nothing-pending reply from execute.
		if !p.mentioned {
			c.mu.Lock()
			pend, has := c.pending[pendingKey(inv)]
			c.mu.Unlock()
			if !has || time.Now().After(pend.expires) {
				return
			}
		}
	} else if p.private {
		reply := "`" + p.verb.name + "` is config-thread only. `/config` opens yours; nothing executed here."
		c.audit(inv, p.verb.name+":public-refused",
			redactTokenMaterial(m.Content), 403, false)
		c.postChannelReply(ctx, m.ChannelID, reply)
		return
	} else if !p.ok {
		// mentioned but unknown/invalid grammar: execute gives the
		// unknown-verb / usage reply. bare invalid never reaches
		// here (silence above).
		if p.verb.name != "" {
			c.postChannelReply(ctx, m.ChannelID,
				"usage: `"+p.verb.usage+"`")
			c.audit(inv, p.verb.name, redactTokenMaterial(m.Content), 400, false)
			return
		}
	}
	res := c.execute(ctx, inv, m.Content, false)
	if res.reply == "" {
		return // faithful silence (np idle)
	}
	c.postChannelReply(ctx, m.ChannelID, res.reply)
}

func (c *controlCore) postChannelReply(ctx context.Context, channelID, reply string) {
	if _, _, err := c.svc.discord.do(ctx, "POST",
		"/channels/"+channelID+"/messages",
		map[string]any{
			"content":          truncateRunes(reply, 2000),
			"allowed_mentions": map[string]any{"parse": []string{}},
		}, ""); err != nil {
		log.Printf("gateway: channel reply in %s: %v", channelID, err)
	}
}
