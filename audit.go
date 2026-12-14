package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// append-only, hash-chained audit log (jsonl). one row per mutating
// call, including rejected ones. args are hashed, never stored raw —
// message bodies and reasons don't belong in a second copy. the token
// never appears here.
type auditLog struct {
	mu   sync.Mutex
	path string
	last string // hash of previous row, "" at genesis
}

type auditRow struct {
	TS       string `json:"ts"`
	Tool     string `json:"tool"`
	Actor    string `json:"actor"`
	ArgsHash string `json:"args_sha256"`
	Confirm  bool   `json:"confirm,omitempty"`
	HasReasn bool   `json:"has_reason,omitempty"`
	Status   int    `json:"status"`
	OK       bool   `json:"ok"`
	Prev     string `json:"prev"`
	Hash     string `json:"hash"`
}

func openAudit(path string) (*auditLog, error) {
	a := &auditLog{path: path}
	if path == "" {
		return a, nil // in-memory chain only (tests)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			var row auditRow
			if json.Unmarshal(sc.Bytes(), &row) == nil && row.Hash != "" {
				a.last = row.Hash
			}
		}
	}
	return a, nil
}

func (a *auditLog) record(tool string, rawArgs []byte, confirm, hasReason bool, status int, ok bool) {
	a.recordActor(tool, "casu-mcp", rawArgs, confirm, hasReason, status, ok)
}

func (a *auditLog) recordActor(tool, actor string, rawArgs []byte, confirm, hasReason bool, status int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	argsHash := sha256.Sum256(rawArgs)
	row := auditRow{
		TS:       time.Now().UTC().Format(time.RFC3339Nano),
		Tool:     tool,
		Actor:    actor,
		ArgsHash: hex.EncodeToString(argsHash[:]),
		Confirm:  confirm,
		HasReasn: hasReason,
		Status:   status,
		OK:       ok,
		Prev:     a.last,
	}
	unsigned, _ := json.Marshal(row)
	h := sha256.Sum256(append([]byte(a.last), unsigned...))
	row.Hash = hex.EncodeToString(h[:])
	line, _ := json.Marshal(row)
	if a.path != "" {
		if f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.Write(append(line, '\n'))
			f.Sync()
			f.Close()
		}
	}
	a.last = row.Hash
}

// verifyAuditChain re-reads a log file and checks every link.
func verifyAuditChain(path string) (int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	prev := ""
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var row auditRow
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			return n, false
		}
		if row.Prev != prev {
			return n, false
		}
		want := row.Hash
		row.Hash = ""
		unsigned, _ := json.Marshal(row)
		h := sha256.Sum256(append([]byte(prev), unsigned...))
		if hex.EncodeToString(h[:]) != want {
			return n, false
		}
		prev = want
		n++
	}
	return n, true
}
