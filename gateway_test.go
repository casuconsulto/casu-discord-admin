package main

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake gateway: websocket upgrade + scripted connections.
type fakeGateway struct {
	srv   *httptest.Server
	mu    sync.Mutex
	conns int
}

func newFakeGateway(t *testing.T, script func(conn int, br *bufio.Reader, c net.Conn)) *fakeGateway {
	t.Helper()
	fg := &fakeGateway{}
	fg.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("no hijacker")
			return
		}
		conn, brw, err := hj.Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		sum := sha1.Sum([]byte(r.Header.Get("Sec-Websocket-Key") + wsGUID))
		fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"+
			"Connection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(sum[:]))
		brw.Flush()
		fg.mu.Lock()
		fg.conns++
		n := fg.conns
		fg.mu.Unlock()
		script(n, brw.Reader, conn)
	}))
	t.Cleanup(fg.srv.Close)
	return fg
}

func (fg *fakeGateway) url() string {
	return "ws" + strings.TrimPrefix(fg.srv.URL, "http")
}

func gwSend(t *testing.T, c net.Conn, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := writeServerFrame(c, wsOpText, b); err != nil {
		t.Errorf("fake gateway send: %v", err)
	}
}

func gwRead(t *testing.T, br *bufio.Reader, c net.Conn) gatewayPayload {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, op, payload, err := readFrame(br)
	if err != nil {
		t.Errorf("fake gateway read: %v", err)
		return gatewayPayload{Op: -1}
	}
	if op == wsOpClose {
		return gatewayPayload{Op: -2}
	}
	var p gatewayPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		t.Errorf("fake gateway payload: %v (%s)", err, payload)
	}
	return p
}

func gwHello(t *testing.T, c net.Conn, intervalMs int) {
	gwSend(t, c, map[string]any{"op": 10, "d": map[string]any{
		"heartbeat_interval": intervalMs}})
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestGatewayOffEnv(t *testing.T) {
	t.Setenv("GATEWAY", "off")
	if loadControlConfig().gatewayEnabled {
		t.Fatal("GATEWAY=off should disable")
	}
	t.Setenv("GATEWAY", "")
	if !loadControlConfig().gatewayEnabled {
		t.Fatal("gateway should default on")
	}
}

func TestFrameCodec(t *testing.T) {
	for _, n := range []int{0, 5, 200, 70000} {
		payload := make([]byte, n)
		for i := range payload {
			payload[i] = byte(i % 251)
		}
		client, server := net.Pipe()
		go func() {
			ws := &wsConn{conn: client, br: bufio.NewReader(client)}
			_ = ws.writeFrame(wsOpText, payload) // masked client frame
			client.Close()
		}()
		fin, op, got, err := readFrame(bufio.NewReader(server))
		server.Close()
		if err != nil || !fin || op != wsOpText || len(got) != n {
			t.Fatalf("n=%d fin=%v op=%d len=%d err=%v", n, fin, op, len(got), err)
		}
		for i := range got {
			if got[i] != payload[i] {
				t.Fatalf("n=%d byte %d differs (mask broken)", n, i)
			}
		}
	}
}

// identify (intents, no presence) -> READY -> MESSAGE_CREATE in a
// config thread executes + replies; the poller seeing the same
// message afterwards does not re-execute (shared dedupe).
func TestGatewayMessageAndPollerDedupe(t *testing.T) {
	var mu sync.Mutex
	var posts []string
	mux := http.NewServeMux()
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/roles", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id":"`+defaultControlGuildID+`","name":"@everyone","position":0},
			{"id":"r-tacitus","name":"tacitus","position":2,"managed":true}]`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"`+defaultControlGuildID+`","owner_id":"owner1"}`)
	})
	mux.HandleFunc("/guilds/"+defaultControlGuildID+"/members/"+defaultAppID,
		func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"roles":["r-tacitus"]}`) })
	mux.HandleFunc("/channels/t1/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			mu.Lock()
			posts = append(posts, string(buf[:n]))
			mu.Unlock()
			fmt.Fprint(w, `{"id":"999"}`)
			return
		}
		// poller sees the same message the gateway already handled
		fmt.Fprint(w, `[{"id":"100","type":0,"content":"help",
			"author":{"id":"owner1","username":"oz","bot":false},
			"member":{"roles":[]}}]`)
	})
	rest := httptest.NewServer(mux)
	t.Cleanup(rest.Close)

	identify := make(chan map[string]any, 1)
	fg := newFakeGateway(t, func(conn int, br *bufio.Reader, c net.Conn) {
		defer c.Close()
		gwHello(t, c, 60000)
		p := gwRead(t, br, c)
		if p.Op != 2 {
			t.Errorf("first payload op = %d, want identify (2)", p.Op)
			return
		}
		var d map[string]any
		_ = json.Unmarshal(p.D, &d)
		identify <- d
		gwSend(t, c, map[string]any{"op": 0, "t": "READY", "s": 1, "d": map[string]any{
			"session_id": "sess1", "resume_gateway_url": fgURL(t)}})
		gwSend(t, c, map[string]any{"op": 0, "t": "MESSAGE_CREATE", "s": 2, "d": map[string]any{
			"id": "100", "type": 0, "content": "help",
			"guild_id": defaultControlGuildID, "channel_id": "t1",
			"author": map[string]any{"id": "owner1", "username": "oz", "bot": false},
			"member": map[string]any{"roles": []string{}},
		}})
		// hold the connection open until the test stops the client
		_, _, _, _ = readFrame(br)
	})

	fgURLValue = fg.url()
	audit, _ := openAudit(filepath.Join(t.TempDir(), "audit.jsonl"))
	svc := &service{discord: newDiscordClient(rest.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	cfg.gatewayEnabled = true
	cfg.gatewayURL = fg.url()
	c := newControlCore(svc, cfg)
	c.state.Threads["owner1"] = &threadReg{ThreadID: "t1", Cursor: "0", Seen: map[string]bool{}}
	c.startGateway()
	t.Cleanup(c.gateway.stopGateway)

	select {
	case d := <-identify:
		intents := int(d["intents"].(float64))
		if intents != gatewayIntents {
			t.Fatalf("intents = %d, want %d", intents, gatewayIntents)
		}
		if intents&(1<<8) != 0 {
			t.Fatal("presence intent must not be subscribed")
		}
		if intents&intentMessageContent == 0 || intents&intentGuildMembers == 0 {
			t.Fatal("message-content + members intents required")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no identify")
	}

	waitFor(t, "gateway reply post", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, post := range posts {
			if strings.Contains(post, "verb") {
				return true
			}
		}
		return false
	})
	mu.Lock()
	postsBeforePoll := len(posts)
	mu.Unlock()
	if !c.gateway.connected() {
		t.Fatal("gateway should report connected after READY")
	}
	if st := c.gateway.snapshot(); st.EventsSeen < 2 || st.LastType != "MESSAGE_CREATE" {
		t.Fatalf("status = %+v", st)
	}
	// poller fallback sees the same message: dedupe, no re-execute
	if _, err := c.pollThreadsOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posts) != postsBeforePoll {
		t.Fatalf("poller re-executed gateway message: posts=%v", posts)
	}
}

// fgURL is filled by the test before READY is sent; the resume url
// value itself is not exercised in the dedupe test.
var fgURLValue string

func fgURL(t *testing.T) string { return fgURLValue }

// heartbeat + ack, close -> resume with session+seq, invalid
// session (not resumable) -> fresh identify.
func TestGatewayHeartbeatResumeInvalidSession(t *testing.T) {
	ops := make(chan string, 16)
	fg := newFakeGateway(t, func(conn int, br *bufio.Reader, c net.Conn) {
		defer c.Close()
		switch conn {
		case 1:
			gwHello(t, c, 100)
			p := gwRead(t, br, c)
			ops <- fmt.Sprintf("conn1 op%d", p.Op)
			gwSend(t, c, map[string]any{"op": 0, "t": "READY", "s": 7, "d": map[string]any{
				"session_id": "sess9", "resume_gateway_url": ""}})
			// heartbeat arrives (first after interval*jitter)
			for {
				p = gwRead(t, br, c)
				if p.Op == 1 {
					ops <- "heartbeat"
					gwSend(t, c, map[string]any{"op": 11})
					break
				}
				if p.Op < 0 {
					return
				}
			}
			// drop with a resumable close code
			_ = writeServerFrame(c, wsOpClose, []byte{0x0f, 0xa0}) // 4000
		case 2:
			gwHello(t, c, 60000)
			p := gwRead(t, br, c)
			var d map[string]any
			_ = json.Unmarshal(p.D, &d)
			ops <- fmt.Sprintf("conn2 op%d session=%v seq=%v", p.Op, d["session_id"], d["seq"])
			gwSend(t, c, map[string]any{"op": 9, "d": false}) // invalid, not resumable
		case 3:
			gwHello(t, c, 60000)
			p := gwRead(t, br, c)
			ops <- fmt.Sprintf("conn3 op%d", p.Op)
			gwSend(t, c, map[string]any{"op": 0, "t": "READY", "s": 1, "d": map[string]any{
				"session_id": "sess10", "resume_gateway_url": ""}})
			_, _, _, _ = readFrame(br)
		}
	})
	fgURLValue = fg.url()

	var calls []string
	c := testCore(t, &calls)
	c.cfg.gatewayEnabled = true
	c.cfg.gatewayURL = fg.url()
	c.gateway = newGatewayClient(c)
	c.startGateway()
	t.Cleanup(c.gateway.stopGateway)

	want := []string{"conn1 op2", "heartbeat", "conn2 op6 session=sess9 seq=7", "conn3 op2"}
	for _, w := range want {
		select {
		case got := <-ops:
			if got != w {
				t.Fatalf("gateway sequence: got %q, want %q", got, w)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("timed out waiting for %q", w)
		}
	}
	waitFor(t, "reconnected after re-identify", c.gateway.connected)
}

// cult guild events: refused + audited, never executed.
func TestGatewayCultRefused(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	audit, _ := openAudit(auditPath)
	var calls []string
	fake := fakeControlDiscord(t, &calls)
	svc := &service{discord: newDiscordClient(fake.URL, "test-token"), audit: audit}
	cfg := loadControlConfig()
	cfg.statePath = filepath.Join(t.TempDir(), "control.json")
	c := newControlCore(svc, cfg)
	c.state.Threads["owner1"] = &threadReg{ThreadID: "t1", Cursor: "0", Seen: map[string]bool{}}

	ev := gatewayEvent{Type: "MESSAGE_CREATE", Data: json.RawMessage(
		`{"id":"555","type":0,"content":"help","guild_id":"` + cultGuildID +
			`","channel_id":"t1","author":{"id":"owner1","username":"oz","bot":false}}`)}
	c.onGatewayMessageCreate(context.Background(), ev)
	if len(calls) != 0 {
		t.Fatalf("cult event touched discord: %v", calls)
	}
	b, _ := os.ReadFile(auditPath)
	if !strings.Contains(string(b), "gateway-refused") {
		t.Fatalf("cult refusal not audited: %s", b)
	}
}
