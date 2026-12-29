package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Install is one copy of the Spotify app.
type Install struct {
	Prefs string   // its settings file
	Start []string // how to launch it
}

const prefAddr = `network.proxy.addr="` + proxyAddr + `@http"`

func editPrefs(s string, lines []string) string {
	nl := "\n"
	if strings.Contains(s, "\r\n") {
		nl = "\r\n"
	}
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if l != "" && !strings.HasPrefix(l, "network.proxy.") {
			out = append(out, l)
		}
	}
	return strings.Join(append(out, lines...), nl) + nl
}

func proxyLines(s string) (r []string) {
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(l, "network.proxy.") {
			r = append(r, l)
		}
	}
	return
}

func applied(in []Install) bool {
	for _, i := range in {
		b, _ := os.ReadFile(i.Prefs)
		if !strings.Contains(string(b), prefAddr) {
			return false
		}
	}
	return len(in) > 0
}

// setSpotify points every installed copy here (on), or puts back what the user had before (off).
// Spotify must be closed: it rewrites the file when it exits.
func setSpotify(on bool) error {
	for _, i := range spotifyInstalls() {
		b, _ := os.ReadFile(i.Prefs)
		bak := i.Prefs + ".before-spotify-life"
		var lines []string
		if on {
			if _, err := os.Stat(bak); err != nil && !strings.Contains(string(b), prefAddr) {
				if err := writePrivate(bak, b); err != nil {
					return err
				}
			}
			lines = []string{prefAddr, "network.proxy.mode=2"}
		} else {
			if !strings.Contains(string(b), prefAddr) {
				os.Remove(bak)
				continue
			}
			if o, err := os.ReadFile(bak); err == nil {
				lines = proxyLines(string(o))
			}
		}
		if err := os.MkdirAll(filepath.Dir(i.Prefs), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(i.Prefs, []byte(editPrefs(string(b), lines)), 0o600); err != nil {
			return err
		}
		if !on {
			os.Remove(bak)
		}
	}
	return nil
}

func stopSpotify() {
	if !spotifyRunning() {
		return
	}
	askSpotifyToQuit()
	for i := 0; i < 16 && spotifyRunning(); i++ {
		time.Sleep(250 * time.Millisecond)
	}
	if spotifyRunning() {
		killSpotify()
		time.Sleep(time.Second)
	}
}

func startSpotify() {
	if in := spotifyInstalls(); len(in) > 0 {
		launch(in[0].Start...)
	}
}
