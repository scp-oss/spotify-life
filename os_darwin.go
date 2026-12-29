package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	osName = "macos"
	label  = "io.github.scp-oss.spotify-life"
)

// Without administrator rights macOS allows port 443 only on every address at once; serveSNI refuses outside callers.
var sniAddrs = [][2]string{{"tcp4", "0.0.0.0:443"}, {"tcp6", "[::]:443"}}

func dataDir() string  { return home("Library/Application Support/SpotifyLife") }
func openURL(u string) { quiet("open", u) }
func flushDNS() {
	quiet("dscacheutil", "-flushcache")
	quiet("killall", "-HUP", "mDNSResponder")
}

func spotifyInstalls() []Install {
	for _, p := range []string{"/Applications/Spotify.app", home("Applications/Spotify.app")} {
		if fileExists(p) {
			return []Install{{Prefs: home("Library/Application Support/Spotify/prefs"), Start: []string{"open", p}}}
		}
	}
	return nil
}

func spotifyRunning() bool { _, err := quiet("pgrep", "-x", "Spotify"); return err == nil }
func askSpotifyToQuit()    { quiet("osascript", "-e", `tell application "Spotify" to quit`) }
func killSpotify()         { quiet("pkill", "-x", "Spotify") }

func plist() string     { return home("Library/LaunchAgents/" + label + ".plist") }
func autostartOn() bool { return fileExists(plist()) }

func setAutostart(on bool, exe string) error {
	quiet("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label))
	if !on {
		os.Remove(plist())
		return nil
	}
	os.MkdirAll(filepath.Dir(plist()), 0o755)
	x := strings.NewReplacer("&", "&amp;", "<", "&lt;").Replace(exe)
	return os.WriteFile(plist(), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>`+label+`</string>
<key>ProgramArguments</key><array><string>`+x+`</string><string>run</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
<key>ProcessType</key><string>Interactive</string>
</dict></plist>
`), 0o644)
}

func startDaemon(exe string) error {
	if _, err := quiet("launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), plist()); err == nil {
		return nil
	}
	return launch(exe, "run")
}
func restartSelf(a *App) { a.listenSNI() }

func elevate(exe, arg string) error {
	q := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace("'" + strings.ReplaceAll(exe, "'", `'\''`) + "' hosts " + arg)
	out, err := quiet("osascript", "-e", `do shell script "`+q+`" with administrator privileges`)
	if err != nil {
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

func afterHosts(bool) error { return nil }

func findChromium() []string {
	for _, n := range []string{"Google Chrome", "Google Chrome Dev", "Microsoft Edge", "Brave Browser", "Vivaldi", "Chromium", "Yandex"} {
		for _, d := range []string{"/Applications/", home("Applications/")} {
			if f := d + n + ".app/Contents/MacOS/" + n; fileExists(f) {
				return []string{f}
			}
		}
	}
	return nil
}

func russian() bool {
	s, _ := quiet("defaults", "read", "-g", "AppleLanguages")
	return strings.Contains(strings.SplitN(s, ",", 2)[0], "ru")
}
