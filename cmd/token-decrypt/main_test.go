package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake token with discord-ish shape, built programmatically so no
// token-shaped literal trips github push protection. not a credential.
var fakeToken = strings.Repeat("A", 24) + ".Gabcde." + strings.Repeat("b", 38)

func encryptFor(t *testing.T, pub *rsa.PublicKey, plaintext string) string {
	t.Helper()
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, []byte(plaintext), nil)
	if err != nil {
		t.Fatal(err)
	}
	return marker + base64.StdEncoding.EncodeToString(ct)
}

func TestRoundtrip(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	// marker embedded in chat-like surrounding text
	paste := "here you go:\n" + encryptFor(t, &key.PublicKey, fakeToken) + "\nthanks"
	ct, err := parseCiphertext(paste)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decryptToken(key, ct)
	if err != nil {
		t.Fatal(err)
	}
	if got != fakeToken {
		t.Fatalf("roundtrip mismatch (len got=%d want=%d)", len(got), len(fakeToken))
	}
	if s := shape(got); !strings.Contains(s, "dots=2") {
		t.Fatalf("shape = %q, want dots=2", s)
	}
}

func TestWrongKeyFails(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	ct, err := parseCiphertext(encryptFor(t, &key.PublicKey, fakeToken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decryptToken(other, ct); err == nil {
		t.Fatal("wrong key decrypted successfully")
	}
}

func TestMarkerParsing(t *testing.T) {
	if _, err := parseCiphertext("no marker here"); err == nil {
		t.Fatal("missing marker accepted")
	}
	if _, err := parseCiphertext(marker + "!!!not-base64!!!"); err == nil {
		t.Fatal("bad base64 accepted")
	}
}

func TestUpsertEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("DISCORD_ADMIN_HMAC_SECRET=keepme\nDISCORD_BOT_TOKEN=old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := upsertEnv(path, "DISCORD_BOT_TOKEN", fakeToken); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "DISCORD_ADMIN_HMAC_SECRET=keepme") {
		t.Fatal("existing lines not preserved")
	}
	if !strings.Contains(string(data), "DISCORD_BOT_TOKEN="+fakeToken) {
		t.Fatal("token not upserted")
	}
	if strings.Contains(string(data), "old") {
		t.Fatal("old token value survived")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("env mode = %o, want 600", info.Mode().Perm())
	}
	// fresh file creation
	fresh := filepath.Join(dir, "fresh.env")
	if err := upsertEnv(fresh, "DISCORD_BOT_TOKEN", fakeToken); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(fresh)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("fresh env mode = %o, want 600", info.Mode().Perm())
	}
}

func TestValidate(t *testing.T) {
	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/users/@me" {
			t.Errorf("path = %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"id":"1581938477883199589","username":"tacitus","bot":true}`)
	}))
	defer srv.Close()
	id, err := validate(srv.URL, fakeToken, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if id.Username != "tacitus" || !id.Bot {
		t.Fatalf("identity = %+v", id)
	}
	if sawAuth != "Bot "+fakeToken {
		t.Fatal("authorization header was not Bot auth")
	}
	// rejection surfaces status, never the token
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer bad.Close()
	if _, err := validate(bad.URL, fakeToken, bad.Client()); err == nil ||
		strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("bad-token error = %v", err)
	}
}
