package main

// discord gateway listener (oz dec 19 2026: "build the gateway
// listener because we might have other things we want it to do in
// the future that would benefit from having that").
//
// extensible event surface, not a one-off: handlers register by
// dispatch event type (gatewayClient.on), v1 handler is
// MESSAGE_CREATE in registered config threads -> the same execute
// path as the thread poller, deduped by message id (shared seen
// state + in-flight claim in processThreadMessage). the poller
// stays as fallback: relaxed to 120s while the gateway is healthy,
// back to CONTROL_POLL_SECS when it is down (see threadPollLoop).
//
// websocket client is hand-rolled on stdlib (net + crypto/tls +
// http upgrade + rfc6455 framing) so the repo keeps zero go deps;
// the framing surface discord needs is small and test-covered
// (gateway_test.go fake server). token rides only in the
// identify/resume payloads, never logged.
//
// intents: GUILDS, GUILD_MEMBERS (future join/part handler),
// GUILD_MESSAGES, GUILD_MESSAGE_REACTIONS (future reaction
// handler), MESSAGE_CONTENT (config thread text; oz enabled the
// privileged intent dec 19 2026). presence intent is enabled in
// the portal but deliberately NOT subscribed — least surface;
// adding an intent or a handler is an oz ask, not a drive-by.
//
// kill switch: GATEWAY=off (poller-only, pre-dec-19 behavior).

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	intentGuilds               = 1 << 0
	intentGuildMembers         = 1 << 1
	intentGuildMessages        = 1 << 9
	intentGuildMessageReaction = 1 << 10
	intentMessageContent       = 1 << 15
	// intentGuildPresences = 1 << 8 — enabled in portal, NOT
	// subscribed (least surface; see header).

	gatewayIntents = intentGuilds | intentGuildMembers |
		intentGuildMessages | intentGuildMessageReaction |
		intentMessageContent

	cultGuildID = "418977829053661196" // hands-off; events refused+audited
)

// --- event registry --------------------------------------------------------

type gatewayEvent struct {
	Type string
	Seq  int64
	Data json.RawMessage
}

type gatewayHandler func(ctx context.Context, ev gatewayEvent)

type gatewayStatus struct {
	Enabled    bool      `json:"enabled"`
	Connected  bool      `json:"connected"`
	Since      time.Time `json:"since,omitempty"`
	EventsSeen int64     `json:"events_seen"`
	LastEvent  time.Time `json:"last_event,omitempty"`
	LastType   string    `json:"last_event_type,omitempty"`
	Reconnects int64     `json:"reconnects"`
	Dropped    int64     `json:"dropped_events"`
	Fatal      string    `json:"fatal,omitempty"`
	Intents    int       `json:"intents"`
	Handlers   []string  `json:"handlers,omitempty"`
}

type gatewayClient struct {
	core  *controlCore
	token string

	mu       sync.Mutex
	handlers map[string][]gatewayHandler
	status   gatewayStatus

	sessionID string
	resumeURL string
	seq       atomic.Int64
	queue     chan gatewayEvent
	stop      chan struct{}
	stopOnce  sync.Once
	curWS     *wsConn
}

func newGatewayClient(core *controlCore) *gatewayClient {
	return &gatewayClient{
		core:     core,
		token:    core.svc.discord.token,
		handlers: map[string][]gatewayHandler{},
		queue:    make(chan gatewayEvent, 256),
		stop:     make(chan struct{}),
		status:   gatewayStatus{Enabled: core.cfg.gatewayEnabled, Intents: gatewayIntents},
	}
}

// on registers a handler for a dispatch event type (e.g.
// "MESSAGE_CREATE", "GUILD_MEMBER_ADD"). handlers run on a single
// dispatch goroutine, in arrival order; a slow handler delays later
// events, so heavy work should hand off. new handlers need an oz
// ask (CONTROL-SPEC.md gateway section).
func (g *gatewayClient) on(eventType string, h gatewayHandler) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.handlers[eventType] = append(g.handlers[eventType], h)
}

func (g *gatewayClient) snapshot() gatewayStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.status
	for t := range g.handlers {
		st.Handlers = append(st.Handlers, t)
	}
	return st
}

func (g *gatewayClient) connected() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status.Connected
}

func (g *gatewayClient) setStatus(fn func(*gatewayStatus)) {
	g.mu.Lock()
	fn(&g.status)
	g.mu.Unlock()
}

// startGateway wires the v1 handler and launches the run loop +
// dispatch worker. no-op when GATEWAY=off.
func (c *controlCore) startGateway() {
	if !c.cfg.gatewayEnabled {
		log.Printf("gateway: disabled (GATEWAY=off), poller-only")
		return
	}
	c.gateway.on("MESSAGE_CREATE", c.onGatewayMessageCreate)
	go c.gateway.dispatchLoop()
	go c.gateway.run()
}

func (g *gatewayClient) dispatchLoop() {
	for ev := range g.queue {
		g.mu.Lock()
		hs := append([]gatewayHandler{}, g.handlers[ev.Type]...)
		g.mu.Unlock()
		for _, h := range hs {
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			h(ctx, ev)
			cancel()
		}
	}
}

// --- run loop: connect, heartbeat, resume, backoff --------------------------

type gatewayPayload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
}

func (g *gatewayClient) gatewayBaseURL(ctx context.Context) (string, error) {
	if g.core.cfg.gatewayURL != "" {
		return g.core.cfg.gatewayURL, nil
	}
	raw, _, err := g.core.svc.discord.do(ctx, "GET", "/gateway/bot", nil, "")
	if err != nil {
		return "", err
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.URL == "" {
		return "", fmt.Errorf("gateway/bot returned no url")
	}
	return out.URL, nil
}

func backoff(attempt int) time.Duration {
	d := time.Second << min(attempt, 6) // 1s..64s
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(d/2)))
	if err != nil {
		return d
	}
	return d/2 + time.Duration(n.Int64()) // jitter: [d/2, d)
}

func (g *gatewayClient) stopGateway() {
	g.stopOnce.Do(func() {
		close(g.stop)
		g.mu.Lock()
		ws := g.curWS
		g.mu.Unlock()
		if ws != nil {
			ws.close()
		}
	})
}

func (g *gatewayClient) run() {
	attempt := 0
	for {
		select {
		case <-g.stop:
			return
		default:
		}
		fatal, ready := g.session()
		if fatal != "" {
			g.setStatus(func(st *gatewayStatus) {
				st.Connected = false
				st.Fatal = fatal
			})
			log.Printf("gateway: fatal, not reconnecting: %s", fatal)
			return
		}
		if ready {
			attempt = 0
		}
		g.setStatus(func(st *gatewayStatus) {
			st.Connected = false
			st.Reconnects++
		})
		wait := backoff(attempt)
		attempt++
		log.Printf("gateway: reconnecting in %s", wait.Round(time.Millisecond))
		select {
		case <-g.stop:
			return
		case <-time.After(wait):
		}
	}
}

// session runs one connection until it drops. returns a fatal
// reason (auth/intent close codes — reconnecting would loop) and
// whether READY/RESUMED was reached (resets backoff).
func (g *gatewayClient) session() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	base := g.resumeURL
	if base == "" || g.sessionID == "" {
		var err error
		base, err = g.gatewayBaseURL(ctx)
		if err != nil {
			cancel()
			log.Printf("gateway: %v", err)
			return "", false
		}
	}
	ws, err := dialWS(ctx, base+"?v=10&encoding=json")
	cancel()
	if err != nil {
		log.Printf("gateway: dial: %v", err)
		return "", false
	}
	g.mu.Lock()
	g.curWS = ws
	g.mu.Unlock()
	defer ws.close()

	var (
		ready     bool
		hbStop    = make(chan struct{})
		hbDone    = make(chan struct{})
		ackSeen   atomic.Int64
		hbSent    atomic.Int64
		heartbeat = func() {}
	)
	hbStarted := false
	defer func() {
		close(hbStop)
		if hbStarted {
			<-hbDone
		}
	}()

	for {
		op, payload, err := ws.readMessage()
		if err != nil {
			if ce, ok := err.(*wsCloseError); ok {
				switch ce.code {
				case 4004, 4010, 4011, 4012, 4013, 4014:
					return fmt.Sprintf("close %d (auth/intent/config — fix in portal or GATEWAY=off)", ce.code), ready
				case 4007, 4009:
					g.sessionID, g.resumeURL = "", ""
				}
				log.Printf("gateway: closed %d %s", ce.code, ce.reason)
			} else {
				log.Printf("gateway: read: %v", err)
			}
			return "", ready
		}
		if op != wsOpText && op != wsOpBinary {
			continue
		}
		var p gatewayPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			continue
		}
		if p.S != nil {
			g.seq.Store(*p.S)
		}
		switch p.Op {
		case 10: // hello -> heartbeat + identify/resume
			var hello struct {
				HeartbeatInterval int `json:"heartbeat_interval"`
			}
			_ = json.Unmarshal(p.D, &hello)
			if hello.HeartbeatInterval <= 0 {
				hello.HeartbeatInterval = 41250
			}
			heartbeat = func() {
				seq := g.seq.Load()
				var d any
				if seq > 0 {
					d = seq
				}
				if err := ws.writeJSON(map[string]any{"op": 1, "d": d}); err == nil {
					hbSent.Add(1)
				}
			}
			if !hbStarted {
				hbStarted = true
				go func() {
					defer close(hbDone)
					interval := time.Duration(hello.HeartbeatInterval) * time.Millisecond
					// first heartbeat after interval*jitter (discord docs)
					n, _ := rand.Int(rand.Reader, big.NewInt(1000))
					first := time.Duration(float64(interval) * float64(n.Int64()) / 1000)
					t := time.NewTimer(first)
					defer t.Stop()
					for {
						select {
						case <-hbStop:
							return
						case <-t.C:
							if hbSent.Load() > ackSeen.Load() {
								// missed ack: zombie connection
								log.Printf("gateway: heartbeat ack missed, reconnecting")
								ws.close()
								return
							}
							heartbeat()
							t.Reset(interval)
						}
					}
				}()
			}
			if g.sessionID != "" {
				_ = ws.writeJSON(map[string]any{"op": 6, "d": map[string]any{
					"token": g.token, "session_id": g.sessionID, "seq": g.seq.Load(),
				}})
			} else {
				_ = ws.writeJSON(map[string]any{"op": 2, "d": map[string]any{
					"token":   g.token,
					"intents": gatewayIntents,
					"properties": map[string]any{
						"os": "linux", "browser": "casu-discord-admin",
						"device": "casu-discord-admin",
					},
				}})
			}
		case 11: // heartbeat ack
			ackSeen.Add(1)
		case 1: // server asks for immediate heartbeat
			heartbeat()
		case 7: // reconnect requested; session resumable
			log.Printf("gateway: server requested reconnect")
			return "", ready
		case 9: // invalid session; d=true resumable
			var resumable bool
			_ = json.Unmarshal(p.D, &resumable)
			if !resumable {
				g.sessionID, g.resumeURL = "", ""
			}
			log.Printf("gateway: invalid session (resumable=%v)", resumable)
			time.Sleep(backoff(1)) // discord: wait 1-5s before re-identify
			return "", ready
		case 0: // dispatch
			g.setStatus(func(st *gatewayStatus) {
				st.EventsSeen++
				st.LastEvent = time.Now()
				st.LastType = p.T
			})
			switch p.T {
			case "READY":
				var r struct {
					SessionID        string `json:"session_id"`
					ResumeGatewayURL string `json:"resume_gateway_url"`
				}
				_ = json.Unmarshal(p.D, &r)
				g.sessionID, g.resumeURL = r.SessionID, r.ResumeGatewayURL
				ready = true
				g.setStatus(func(st *gatewayStatus) {
					st.Connected, st.Since, st.Fatal = true, time.Now(), ""
				})
				log.Printf("gateway: connected (READY, intents %d)", gatewayIntents)
			case "RESUMED":
				ready = true
				g.setStatus(func(st *gatewayStatus) {
					st.Connected, st.Since, st.Fatal = true, time.Now(), ""
				})
				log.Printf("gateway: connected (RESUMED)")
			default:
				ev := gatewayEvent{Type: p.T, Data: p.D}
				if p.S != nil {
					ev.Seq = *p.S
				}
				select {
				case g.queue <- ev:
				default:
					g.setStatus(func(st *gatewayStatus) { st.Dropped++ })
					log.Printf("gateway: dispatch queue full, dropped %s (poller fallback covers config threads)", p.T)
				}
			}
		}
	}
}

// --- v1 handler: config-thread MESSAGE_CREATE --------------------------------

type gatewayMessage struct {
	threadMessage
	GuildID   string `json:"guild_id"`
	ChannelID string `json:"channel_id"`
}

func (c *controlCore) onGatewayMessageCreate(ctx context.Context, ev gatewayEvent) {
	var m gatewayMessage
	if err := json.Unmarshal(ev.Data, &m); err != nil {
		return
	}
	if m.Author.ID == c.cfg.appID || m.Author.Bot {
		return
	}
	if m.GuildID != c.cfg.guildID {
		// allowlist: casuconsulto only. cult events refused +
		// audited (throttled so an active cult channel can't flood
		// the audit chain; every refusal still counts in status
		// events_seen).
		if m.GuildID == cultGuildID {
			c.mu.Lock()
			throttled := time.Since(c.lastCultAudit) < time.Minute
			if !throttled {
				c.lastCultAudit = time.Now()
			}
			c.mu.Unlock()
			if !throttled {
				c.audit(invoker{userID: m.Author.ID, surface: "gateway"},
					"gateway-refused", "MESSAGE_CREATE in non-allowlisted guild "+m.GuildID, 403, false)
			}
		}
		return
	}
	c.mu.Lock()
	var uid string
	var reg *threadReg
	for u, r := range c.state.Threads {
		if r.ThreadID == m.ChannelID {
			uid = u
			cp := *r
			reg = &cp
			break
		}
	}
	c.mu.Unlock()
	if reg == nil {
		// any-channel keyword commands (oz dec 19): bare valid
		// grammar or @tacitus prefix; chatter stays silent.
		c.processChannelMessage(ctx, m)
		return
	}
	if _, err := c.processThreadMessage(ctx, uid, reg, m.threadMessage); err != nil {
		log.Printf("gateway: config thread message %s: %v (poller will retry)", m.ID, err)
	}
}

func (c *controlCore) gatewayStatusLine() string {
	if !c.cfg.gatewayEnabled {
		return "gateway off (GATEWAY=off, poller-only)"
	}
	st := c.gateway.snapshot()
	if st.Fatal != "" {
		return "gateway fatal: " + st.Fatal + " · poller fallback active"
	}
	if st.Connected {
		return fmt.Sprintf("gateway connected %s · events %d · last %s %s",
			time.Since(st.Since).Round(time.Second), st.EventsSeen,
			st.LastType, pollWord(st.LastEvent))
	}
	return fmt.Sprintf("gateway down (reconnects %d, events %d) · poller fallback active",
		st.Reconnects, st.EventsSeen)
}

// --- minimal rfc6455 websocket client (stdlib only) --------------------------

const (
	wsOpContinuation = 0
	wsOpText         = 1
	wsOpBinary       = 2
	wsOpClose        = 8
	wsOpPing         = 9
	wsOpPong         = 10
	wsMaxMessage     = 16 << 20
	wsGUID           = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

type wsCloseError struct {
	code   int
	reason string
}

func (e *wsCloseError) Error() string {
	return fmt.Sprintf("websocket close %d %s", e.code, e.reason)
}

type wsConn struct {
	conn net.Conn
	br   *bufio.Reader
	wmu  sync.Mutex
	once sync.Once
}

func dialWS(ctx context.Context, rawURL string) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "wss" {
			host += ":443"
		} else {
			host += ":80"
		}
	}
	d := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	if u.Scheme == "wss" {
		td := &tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: u.Hostname()}}
		conn, err = td.DialContext(ctx, "tcp", host)
	} else {
		conn, err = d.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return nil, err
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\n"+
		"Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n"+
		"User-Agent: DiscordBot (https://github.com/ozmos343/casu-discord-admin, 0.1.0)\r\n\r\n",
		path, u.Host, key)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: "GET"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	sum := sha1.Sum([]byte(key + wsGUID))
	want := base64.StdEncoding.EncodeToString(sum[:])
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		resp.Header.Get("Sec-Websocket-Accept") != want {
		conn.Close()
		return nil, fmt.Errorf("websocket upgrade refused: %s", resp.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	return &wsConn{conn: conn, br: br}, nil
}

func (w *wsConn) close() {
	w.once.Do(func() { w.conn.Close() })
}

func (w *wsConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.writeFrame(wsOpText, b)
}

// writeFrame sends one masked client frame (rfc6455 §5.3: clients
// MUST mask). payloads here are small (identify/heartbeat).
func (w *wsConn) writeFrame(op int, payload []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	var hdr []byte
	hdr = append(hdr, 0x80|byte(op))
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 0x80|127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, len(payload))
	for i, c := range payload {
		masked[i] = c ^ mask[i%4]
	}
	_ = w.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if _, err := w.conn.Write(hdr); err != nil {
		return err
	}
	_, err := w.conn.Write(masked)
	return err
}

// readMessage assembles one (possibly fragmented) data message,
// answering pings inline. close frames return *wsCloseError.
func (w *wsConn) readMessage() (int, []byte, error) {
	var (
		msgOp   int
		msg     []byte
		started bool
	)
	for {
		fin, op, payload, err := readFrame(w.br)
		if err != nil {
			return 0, nil, err
		}
		switch op {
		case wsOpPing:
			_ = w.writeFrame(wsOpPong, payload)
		case wsOpPong:
			continue
		case wsOpClose:
			code, reason := 1005, ""
			if len(payload) >= 2 {
				code = int(binary.BigEndian.Uint16(payload[:2]))
				reason = strings.TrimSpace(string(payload[2:]))
			}
			return 0, nil, &wsCloseError{code, reason}
		case wsOpText, wsOpBinary:
			if started {
				return 0, nil, fmt.Errorf("websocket: new message before fragmented one finished")
			}
			msgOp, msg, started = op, payload, true
		case wsOpContinuation:
			if !started {
				return 0, nil, fmt.Errorf("websocket: continuation without start")
			}
			msg = append(msg, payload...)
		default:
			return 0, nil, fmt.Errorf("websocket: unknown opcode %d", op)
		}
		if len(msg) > wsMaxMessage {
			return 0, nil, fmt.Errorf("websocket: message over %d bytes", wsMaxMessage)
		}
		if started && fin {
			return msgOp, msg, nil
		}
	}
}

// readFrame reads one frame, unmasking if needed (servers don't
// mask; tests reuse this for the server side).
func readFrame(br *bufio.Reader) (bool, int, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		return false, 0, nil, err
	}
	fin := h[0]&0x80 != 0
	op := int(h[0] & 0x0f)
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(br, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > wsMaxMessage {
		return false, 0, nil, fmt.Errorf("websocket: frame over %d bytes", wsMaxMessage)
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(br, mask[:]); err != nil {
			return false, 0, nil, err
		}
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
	}
	return fin, op, payload, nil
}

// writeServerFrame is test support: unmasked frame, server side.
func writeServerFrame(w io.Writer, op int, payload []byte) error {
	var hdr []byte
	hdr = append(hdr, 0x80|byte(op))
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}
