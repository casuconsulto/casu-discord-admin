package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// recordingDiscord is an httptest fake discord that records every call
// (method, path incl. query, decoded json body, audit reason) and
// replies with a canned body. shared by guild_edit + tools_extra tests.
type recordedCall struct {
	method, path, reason string
	body                 map[string]any
}

type recordingDiscord struct {
	calls   []recordedCall
	respond func(method, path string, body map[string]any) (string, int)
}

func newRecordingService(t *testing.T, respond func(method, path string, body map[string]any) (string, int)) (*service, *recordingDiscord) {
	t.Helper()
	rec := &recordingDiscord{respond: respond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		json.Unmarshal(raw, &body)
		reason, _ := url.QueryUnescape(r.Header.Get("x-audit-log-reason"))
		path := r.URL.EscapedPath()
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		rec.calls = append(rec.calls, recordedCall{r.Method, path, reason, body})
		out, status := `{"ok":true}`, 200
		if rec.respond != nil {
			out, status = rec.respond(r.Method, path, body)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, out)
	}))
	t.Cleanup(srv.Close)
	return &service{discord: newDiscordClient(srv.URL, "test-token")}, rec
}

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
var jpegBytes = append([]byte{0xff, 0xd8, 0xff, 0xe0}, make([]byte, 64)...)

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func TestGuildEditPatchShape(t *testing.T) {
	s, rec := newRecordingService(t, nil)
	_, status, err := s.guildEdit(context.Background(), args{
		"guild_id": "1581938477883199589",
		"name":     "casuconsulto.click",
		"icon":     b64(pngBytes),
		"reason":   "oz asked",
	})
	if err != nil || status != 200 {
		t.Fatalf("status=%d err=%v", status, err)
	}
	call := rec.calls[0]
	if call.method != "PATCH" || call.path != "/guilds/1581938477883199589" {
		t.Fatalf("call = %s %s", call.method, call.path)
	}
	if call.body["name"] != "casuconsulto.click" {
		t.Fatalf("name = %v", call.body["name"])
	}
	icon, _ := call.body["icon"].(string)
	if !strings.HasPrefix(icon, "data:image/png;base64,") {
		t.Fatalf("icon uri = %.40q", icon)
	}
	if call.reason != "oz asked" {
		t.Fatalf("reason = %q", call.reason)
	}
}

func TestSelfEditBanner(t *testing.T) {
	s, rec := newRecordingService(t, nil)
	_, _, err := s.selfEdit(context.Background(), args{
		"banner": b64(jpegBytes), "username": "tacitus",
	})
	if err != nil {
		t.Fatal(err)
	}
	call := rec.calls[0]
	if call.method != "PATCH" || call.path != "/users/@me" {
		t.Fatalf("call = %s %s", call.method, call.path)
	}
	banner, _ := call.body["banner"].(string)
	if !strings.HasPrefix(banner, "data:image/jpeg;base64,") {
		t.Fatalf("banner uri = %.40q", banner)
	}
}

func TestImageValidation(t *testing.T) {
	s, _ := newRecordingService(t, nil)
	cases := map[string]args{
		"bad magic":  {"guild_id": "123456789", "icon": b64([]byte("not an image at all"))},
		"bad base64": {"guild_id": "123456789", "icon": "!!!"},
		"oversize":   {"guild_id": "123456789", "icon": b64(append(pngBytes, make([]byte, maxImageBytes)...))},
		"no fields":  {"guild_id": "123456789"},
		"bad guild":  {"guild_id": "nope", "name": "x"},
	}
	for name, a := range cases {
		if _, _, err := s.guildEdit(context.Background(), a); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := s.selfEdit(context.Background(), args{}); err == nil {
		t.Error("self_edit empty accepted")
	}
	// explicit clear passes nil through
	s2, rec := newRecordingService(t, nil)
	if _, _, err := s2.guildEdit(context.Background(),
		args{"guild_id": "123456789", "icon": ""}); err != nil {
		t.Fatal(err)
	}
	if v, ok := rec.calls[0].body["icon"]; !ok || v != nil {
		t.Fatalf("clear icon = %v", rec.calls[0].body)
	}
}
