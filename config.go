package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func cfgPath() string { return filepath.Join(dataDir(), "proxy.json") }

func loadUpstream() Upstream {
	var u Upstream
	b, err := os.ReadFile(cfgPath())
	if err != nil || json.Unmarshal(b, &u) != nil {
		return Upstream{}
	}
	if u.Pass, err = unprotect(u.Pass); err != nil {
		return Upstream{}
	}
	return u
}

func saveUpstream(u Upstream) error {
	p, err := protect(u.Pass)
	if err != nil {
		return err
	}
	u.Pass = p
	b, _ := json.MarshalIndent(u, "", "  ")
	return writePrivate(cfgPath(), b)
}

func writePrivate(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// uiToken protects the settings page: other sites and other users of the computer do not know it.
func uiToken() string {
	p := filepath.Join(dataDir(), "ui.token")
	if b, err := os.ReadFile(p); err == nil && len(strings.TrimSpace(string(b))) == 32 {
		return strings.TrimSpace(string(b))
	}
	b := make([]byte, 16)
	rand.Read(b)
	t := hex.EncodeToString(b)
	writePrivate(p, []byte(t))
	return t
}
