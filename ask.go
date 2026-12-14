package main

// phase 2: bidipoqo escalation verb (CONTROL-SPEC.md).
//
// submission path, spiked dec 14 2026: bidipoqo's /submit-machine
// accepts a dedicated machine bearer token (BIDIPOQO_SUBMIT_TOKEN),
// deliberately separate from the ui passcode, and /status accepts the
// same token for result polling. both services run on the same ec2
// box, so this service submits over loopback, polls chain state, and
// posts the labeled reply itself. no vm bridge, no passcode anywhere,
// publisher key never leaves the vm (the bidipoqo service signs).
//
// flow: `ask tacitus <text>` (thread) or `/tacitus ask` (slash) ->
// role gate (shared core) -> one-open-per-user check -> submit with
// origin=discord-control and a tightened chain policy -> immediate
// ack naming the job id -> ask poller watches /status every 30s ->
// done: labeled reply in the destination; waiting-on-needs: the
// needs block surfaces in-thread as a question once, polling
// continues (the main agent executes needs via the normal bidipoqo
// chain machinery); failed: labeled failure, never silent stall.
//
// reply destination: the config thread when asked in a thread; the
// asker's own config thread when asked via slash (ack is ephemeral
// and names the thread). never the invoking public channel — the
// framing boundary promises gated-only visibility.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	askOrigin       = "discord-control"
	askMaxChars     = 2000 // web cap parity
	askTurnCap      = 3    // tightened for this origin (default 10)
	askDeadlineSecs = 1800 // tightened (default 3600)
	askPollSecs     = 30
	askGiveUpAfter  = 2 * time.Hour // belt+braces; chain deadline fails it first
	askReplyLabel   = "tacitus (agent, via bidipoqo):"
)

type askRecord struct {
	JobID         string    `json:"job_id"`
	UserID        string    `json:"user_id"`
	Username      string    `json:"username"`
	Surface       string    `json:"surface"`
	DestChannelID string    `json:"dest_channel_id"`
	Text          string    `json:"text"` // truncated copy for context/audit
	SubmittedAt   time.Time `json:"submitted_at"`
	NeedsSurfaced bool      `json:"needs_surfaced,omitempty"`
	PostedChunks  int       `json:"posted_chunks,omitempty"`
	Done          bool      `json:"done,omitempty"`
}

// parseAskText extracts the verbatim ask from raw keyword input
// ("ask tacitus <text>"). raw, not tokens: punctuation and quoting in
// the ask survive untouched. one surrounding quote pair is stripped.
func parseAskText(input string) (string, bool) {
	rest := strings.TrimSpace(input)
	for _, word := range []string{"ask", "tacitus"} {
		if len(rest) < len(word) || !strings.EqualFold(rest[:len(word)], word) {
			return "", false
		}
		// word boundary: "asktacitus" is not the verb.
		if len(rest) > len(word) && rest[len(word)] != ' ' && rest[len(word)] != '\t' {
			return "", false
		}
		rest = strings.TrimSpace(rest[len(word):])
	}
	if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
		rest = strings.TrimSpace(rest[1 : len(rest)-1])
	}
	return rest, rest != ""
}

// frameAsk builds the bidipoqo job text: origin, user, guild, the ask
// verbatim, and the reply boundary. the worker's answer is posted
// back into discord verbatim, so the boundary is stated up front.
func frameAsk(inv invoker, guildID, text string) string {
	return fmt.Sprintf(`[discord-control ask] a role-gated user asked tacitus a question through the discord control surface. answer it; your answer (details.answer) will be posted verbatim into a private discord config thread visible to role-gated users, headed %q.

origin: discord-control (surface: %s)
guild: casuconsulto.click (%s)
user: %s (%s)

boundary: no recovery, health, or private material in the reply — it lands in discord. if the ask needs that material, say so briefly and stop (done=true, no details). answer directly and briefly; do not do other work, do not send messages anywhere else, do not deploy or change anything unless the ask explicitly requests a read-only status check. if answering genuinely requires the main agent (live browser, sending a message, a credential), return the normal needs block instead of guessing.

ask verbatim:
%s`, askReplyLabel, inv.surface, guildID, inv.username, inv.userID, text)
}

func (c *controlCore) bidipoqoConfigured() bool {
	return c.cfg.bidipoqoToken != "" && c.cfg.bidipoqoURL != ""
}

// submitAsk posts one framed job to /submit-machine. returns job id.
func (c *controlCore) submitAsk(ctx context.Context, framed string) (string, error) {
	body := map[string]any{
		"text":   framed,
		"origin": askOrigin,
		"chain":  map[string]any{"turn_cap": askTurnCap, "deadline_seconds": askDeadlineSecs},
	}
	id, status, err := c.bidipoqoSubmit(ctx, body)
	if err != nil && status == 400 {
		// a per-origin policy ceiling below our tightened request
		// rejects the whole submit; retry at service defaults rather
		// than failing every ask.
		delete(body, "chain")
		id, _, err = c.bidipoqoSubmit(ctx, body)
	}
	return id, err
}

func (c *controlCore) bidipoqoSubmit(ctx context.Context, body map[string]any) (string, int, error) {
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimSuffix(c.cfg.bidipoqoURL, "/")+"/api/bidipoqo/submit-machine",
		bytes.NewReader(raw))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("authorization", "Bearer "+c.cfg.bidipoqoToken)
	req.Header.Set("content-type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("bidipoqo unreachable: %v", err)
	}
	defer resp.Body.Close()
	respRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != 200 {
		return "", resp.StatusCode, fmt.Errorf("bidipoqo submit %d: %s",
			resp.StatusCode, truncateRunes(string(respRaw), 200))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respRaw, &out); err != nil || out.ID == "" {
		return "", resp.StatusCode, fmt.Errorf("bidipoqo submit returned no job id")
	}
	return out.ID, resp.StatusCode, nil
}

type askStatus struct {
	ChainState string          `json:"chain_state"`
	Answer     *string         `json:"answer"`
	Needs      json.RawMessage `json:"needs"`
	Error      *string         `json:"error"`
	Result     json.RawMessage `json:"result"`
}

func (c *controlCore) fetchAskStatus(ctx context.Context, jobID string) (*askStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimSuffix(c.cfg.bidipoqoURL, "/")+"/api/bidipoqo/status?id="+jobID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+c.cfg.bidipoqoToken)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("bidipoqo status %d: %s", resp.StatusCode,
			truncateRunes(string(raw), 200))
	}
	var st askStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// runAsk is the verb body. gate + rate already applied by execute().
func (c *controlCore) runAsk(ctx context.Context, inv invoker, input string) (string, int) {
	text, ok := parseAskText(input)
	if !ok {
		return "usage: `ask tacitus <text>` — the text is the question, verbatim.", 400
	}
	if utf8.RuneCountInString(text) > askMaxChars {
		return fmt.Sprintf("ask too long: %d chars, max %d. nothing sent.",
			utf8.RuneCountInString(text), askMaxChars), 400
	}
	if !c.bidipoqoConfigured() {
		return "ask lane not configured on this service (bidipoqo machine token unset). nothing sent.", 503
	}
	// reply destination: thread asked in, else asker's config thread.
	dest := inv.channelID
	if inv.surface != "thread" || dest == "" {
		threadID, _, err := c.openConfigThread(ctx, inv)
		if err != nil {
			return "couldn't open your config thread for the reply: " + err.Error() + " nothing sent.", 502
		}
		dest = threadID
	}

	// one open ask per user; askMu serializes check+submit+record so
	// concurrent slash/thread asks cannot both slip through.
	c.askMu.Lock()
	defer c.askMu.Unlock()
	c.mu.Lock()
	for _, rec := range c.state.Asks {
		if rec.UserID == inv.userID && !rec.Done {
			c.mu.Unlock()
			return fmt.Sprintf("you already have an open ask (job %s, sent %s ago). one at a time — wait for that reply.",
				rec.JobID, time.Since(rec.SubmittedAt).Round(time.Second)), 429
		}
	}
	c.mu.Unlock()

	jobID, err := c.submitAsk(ctx, frameAsk(inv, c.cfg.guildID, text))
	if err != nil {
		return "ask submit failed: " + err.Error(), 502
	}
	c.mu.Lock()
	if c.state.Asks == nil {
		c.state.Asks = map[string]*askRecord{}
	}
	c.state.Asks[jobID] = &askRecord{
		JobID: jobID, UserID: inv.userID, Username: inv.username,
		Surface: inv.surface, DestChannelID: dest,
		Text: truncateRunes(text, 500), SubmittedAt: time.Now(),
	}
	c.saveStateLocked()
	c.mu.Unlock()
	c.audit(inv, "ask-submit", "job "+jobID+" text: "+truncateRunes(text, 200), 200, true)

	if inv.surface == "thread" {
		return fmt.Sprintf("sent to tacitus, job %s — this is the slow lane, minutes, maybe longer. the labeled reply lands here.", jobID), 200
	}
	return fmt.Sprintf("sent to tacitus, job %s — this is the slow lane, minutes, maybe longer. the labeled reply lands in your config thread <#%s>.", jobID, dest), 200
}

func (c *controlCore) openAskCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, rec := range c.state.Asks {
		if !rec.Done {
			n++
		}
	}
	return n
}

// chunkReply splits a labeled reply into discord-sized messages.
// first chunk carries the label + job id; continuations are marked.
func chunkReply(jobID, answer string) []string {
	header := fmt.Sprintf("%s (job %s)\n", askReplyLabel, jobID)
	const limit = 1900
	var chunks []string
	rest := answer
	first := true
	for {
		prefix := header
		if !first {
			prefix = "(continued)\n"
		}
		room := limit - utf8.RuneCountInString(prefix)
		if utf8.RuneCountInString(rest) <= room {
			chunks = append(chunks, prefix+rest)
			return chunks
		}
		cut := room
		runes := []rune(rest)
		// prefer a newline break in the back half of the window.
		for i := room - 1; i > room/2; i-- {
			if runes[i] == '\n' {
				cut = i
				break
			}
		}
		chunks = append(chunks, prefix+string(runes[:cut]))
		rest = strings.TrimLeft(string(runes[cut:]), "\n")
		first = false
	}
}

// needsSummary renders a needs block as a short human question.
func needsSummary(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "something only the main agent can do"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return truncateRunes(s, 500)
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil {
		for _, key := range []string{"summary", "question", "description", "action", "what"} {
			if v, ok := obj[key].(string); ok && v != "" {
				return truncateRunes(v, 500)
			}
		}
	}
	return truncateRunes(string(raw), 500)
}

// answerText picks the reply body out of a done status.
func answerText(st *askStatus) string {
	if st.Answer != nil && strings.TrimSpace(*st.Answer) != "" {
		return *st.Answer
	}
	var res struct {
		Summary string `json:"summary"`
		Details struct {
			Answer string `json:"answer"`
		} `json:"details"`
	}
	if json.Unmarshal(st.Result, &res) == nil {
		if strings.TrimSpace(res.Details.Answer) != "" {
			return res.Details.Answer
		}
		if strings.TrimSpace(res.Summary) != "" {
			return res.Summary
		}
	}
	return "(the job finished with an empty answer)"
}

// postChunks posts reply chunks from rec.PostedChunks onward,
// persisting progress after each so a mid-reply failure resumes
// instead of duplicating. returns true when fully posted.
func (c *controlCore) postChunks(ctx context.Context, rec *askRecord, chunks []string) bool {
	for i := rec.PostedChunks; i < len(chunks); i++ {
		if _, _, err := c.svc.discord.do(ctx, "POST",
			"/channels/"+rec.DestChannelID+"/messages",
			map[string]any{"content": chunks[i]}, ""); err != nil {
			log.Printf("control: ask reply post failed job %s chunk %d: %v", rec.JobID, i, err)
			return false
		}
		c.mu.Lock()
		if r := c.state.Asks[rec.JobID]; r != nil {
			r.PostedChunks = i + 1
			c.saveStateLocked()
		}
		c.mu.Unlock()
		rec.PostedChunks = i + 1
	}
	return true
}

func (c *controlCore) finishAsk(rec *askRecord) {
	c.mu.Lock()
	if r := c.state.Asks[rec.JobID]; r != nil {
		r.Done = true
		c.saveStateLocked()
	}
	c.mu.Unlock()
}

// pollAsksOnce checks every open ask against bidipoqo chain state.
func (c *controlCore) pollAsksOnce(ctx context.Context) {
	if !c.bidipoqoConfigured() {
		return
	}
	c.mu.Lock()
	var open []*askRecord
	for _, rec := range c.state.Asks {
		if !rec.Done {
			cp := *rec
			open = append(open, &cp)
		}
	}
	c.mu.Unlock()

	for _, rec := range open {
		inv := invoker{userID: rec.UserID, username: rec.Username, surface: rec.Surface}
		st, err := c.fetchAskStatus(ctx, rec.JobID)
		if err != nil {
			log.Printf("control: ask status failed job %s: %v", rec.JobID, err)
			continue
		}
		switch st.ChainState {
		case "done":
			answer := answerText(st)
			if c.postChunks(ctx, rec, chunkReply(rec.JobID, answer)) {
				c.finishAsk(rec)
				c.audit(inv, "ask-reply", "job "+rec.JobID+" answer: "+truncateRunes(answer, 200), 200, true)
			}
		case "failed":
			msg := "that ask failed before an answer came back."
			if st.Error != nil && *st.Error != "" {
				msg += " reason: " + truncateRunes(*st.Error, 500)
			}
			if c.postChunks(ctx, rec, chunkReply(rec.JobID, msg)) {
				c.finishAsk(rec)
				c.audit(inv, "ask-reply", "job "+rec.JobID+" failed: "+truncateRunes(msg, 200), 200, false)
			}
		case "waiting-on-needs":
			if !rec.NeedsSurfaced {
				question := fmt.Sprintf("tacitus needs something before job %s can finish: %s\nthe main agent handles that through the bidipoqo chain — no action needed here unless it asks you directly. still polling; the labeled reply lands here when it completes.",
					rec.JobID, needsSummary(st.Needs))
				if _, _, err := c.svc.discord.do(ctx, "POST",
					"/channels/"+rec.DestChannelID+"/messages",
					map[string]any{"content": truncateRunes(question, 2000)}, ""); err == nil {
					c.mu.Lock()
					if r := c.state.Asks[rec.JobID]; r != nil {
						r.NeedsSurfaced = true
						c.saveStateLocked()
					}
					c.mu.Unlock()
					c.audit(inv, "ask-needs", "job "+rec.JobID+" needs: "+truncateRunes(needsSummary(st.Needs), 200), 200, true)
				}
			}
		default: // working / unknown: keep polling, with a give-up bound
			if time.Since(rec.SubmittedAt) > askGiveUpAfter {
				msg := "that ask has been open over 2h with no completion, so i'm closing it here. the job may still finish in bidipoqo; ask again if you still need it."
				if c.postChunks(ctx, rec, chunkReply(rec.JobID, msg)) {
					c.finishAsk(rec)
					c.audit(inv, "ask-reply", "job "+rec.JobID+" gave up after 2h", 200, false)
				}
			}
		}
	}
	c.mu.Lock()
	c.lastAskPoll = time.Now()
	c.mu.Unlock()
}

func (c *controlCore) askPollLoop() {
	for {
		time.Sleep(askPollSecs * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		c.pollAsksOnce(ctx)
		cancel()
	}
}
