// token-decrypt — open a casu-discord-token:v1: ciphertext produced by
// token-paste.html and install the bot token without ever printing it.
//
// usage:
//
//	token-decrypt -check [-validate]            < ciphertext.txt
//	token-decrypt -env-out /path/to/.env        < ciphertext.txt
//
// ciphertext comes from stdin or -in FILE, never argv (argv is visible
// in ps). the token is never printed, logged, or put in an error.
// -check reports shape only (length, dot count). -validate additionally
// calls discord GET /users/@me with Bot auth and reports username/id.
// -env-out upserts DISCORD_BOT_TOKEN= in the env file, mode 600,
// preserving other lines.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const marker = "casu-discord-token:v1:"

// rsa-2048 oaep-sha256 plaintext capacity: 256 - 2*32 - 2.
const maxPlaintext = 190

var ciphertextRe = regexp.MustCompile(regexp.QuoteMeta(marker) + `([A-Za-z0-9+/=]+)`)

// parseCiphertext extracts and base64-decodes the marked ciphertext from
// arbitrary surrounding text (e.g. a chat paste).
func parseCiphertext(input string) ([]byte, error) {
	m := ciphertextRe.FindStringSubmatch(input)
	if m == nil {
		return nil, fmt.Errorf("no %s ciphertext found in input", marker)
	}
	raw, err := base64.StdEncoding.DecodeString(m[1])
	if err != nil {
		return nil, fmt.Errorf("ciphertext is not valid base64: %w", err)
	}
	return raw, nil
}

func loadPrivateKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s: no pem block", path)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		// fall back to pkcs1
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an rsa key", path)
	}
	return rsaKey, nil
}

func decryptToken(key *rsa.PrivateKey, ciphertext []byte) (string, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, key, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt failed (wrong key or corrupted ciphertext)")
	}
	token := strings.TrimSpace(string(plain))
	if len(token) == 0 || len(token) > maxPlaintext {
		return "", fmt.Errorf("decrypted value has implausible length %d", len(token))
	}
	if strings.ContainsAny(token, " \t\r\n") {
		return "", fmt.Errorf("decrypted value contains whitespace; not a token")
	}
	return token, nil
}

// shape describes the token without revealing any of it.
func shape(token string) string {
	return fmt.Sprintf("length=%d dots=%d", len(token), strings.Count(token, "."))
}

// upsertEnv writes KEY=value into the env file at path, preserving other
// lines, mode 600, via a same-directory temp file + rename.
func upsertEnv(path, keyName, value string) error {
	var lines []string
	if existing, err := os.ReadFile(path); err == nil {
		lines = strings.Split(strings.TrimRight(string(existing), "\n"), "\n")
		if len(lines) == 1 && lines[0] == "" {
			lines = nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(line, keyName+"=") {
			lines[i] = keyName + "=" + value
			replaced = true
		}
	}
	if !replaced {
		lines = append(lines, keyName+"="+value)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".env.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

type botIdentity struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Bot      bool   `json:"bot"`
}

// validate asks discord who this token belongs to. returns identity only;
// the token itself never appears in output or errors.
func validate(baseURL, token string, client *http.Client) (*botIdentity, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(baseURL, "/")+"/users/@me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+token)
	req.Header.Set("User-Agent", "casu-discord-admin token-decrypt (https://casuconsulto.click, 1.0)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("discord validation request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("discord rejected the token: http %d", resp.StatusCode)
	}
	var id botIdentity
	if err := json.NewDecoder(resp.Body).Decode(&id); err != nil {
		return nil, fmt.Errorf("discord validation: undecodable response")
	}
	return &id, nil
}

func run() error {
	keyPath := flag.String("key", ".secrets/discord-token-private.pem", "rsa private key pem (mode 600, never committed)")
	inPath := flag.String("in", "", "read ciphertext from this file instead of stdin")
	check := flag.Bool("check", false, "report token shape only; write nothing")
	doValidate := flag.Bool("validate", false, "also validate against discord GET /users/@me (reports username/id only)")
	envOut := flag.String("env-out", "", "upsert DISCORD_BOT_TOKEN into this env file (mode 600)")
	discordBase := flag.String("discord-base", "https://discord.com/api/v10", "discord api base url")
	flag.Parse()

	if !*check && !*doValidate && *envOut == "" {
		return fmt.Errorf("nothing to do: pass -check, -validate, and/or -env-out (the token is never printed)")
	}

	var input []byte
	var err error
	if *inPath != "" {
		input, err = os.ReadFile(*inPath)
	} else {
		input, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		return err
	}
	ciphertext, err := parseCiphertext(string(input))
	if err != nil {
		return err
	}
	key, err := loadPrivateKey(*keyPath)
	if err != nil {
		return err
	}
	token, err := decryptToken(key, ciphertext)
	if err != nil {
		return err
	}

	if *check || *doValidate {
		fmt.Printf("decrypt ok: %s\n", shape(token))
	}
	if *doValidate {
		id, err := validate(*discordBase, token, &http.Client{Timeout: 15 * time.Second})
		if err != nil {
			return err
		}
		fmt.Printf("discord ok: username=%s id=%s bot=%v\n", id.Username, id.ID, id.Bot)
	}
	if *envOut != "" {
		if err := upsertEnv(*envOut, "DISCORD_BOT_TOKEN", token); err != nil {
			return err
		}
		fmt.Printf("wrote DISCORD_BOT_TOKEN to %s (mode 600, value not shown)\n", *envOut)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "token-decrypt:", err)
		os.Exit(1)
	}
}
