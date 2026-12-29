package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const osName = "linux"

var sniAddrs = [][2]string{{"tcp4", "127.0.0.1:443"}, {"tcp6", "[::1]:443"}}

func xdg(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	return home(def)
}

func dataDir() string  { return filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "spotify-life") }
func openURL(u string) { launch("xdg-open", u) }
func flushDNS()        { quiet("resolvectl", "flush-caches") }

func spotifyInstalls() (r []Install) {
	if p, err := exec.LookPath("spotify"); err == nil && !strings.Contains(p, "/snap/") {
		r = append(r, Install{Prefs: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "spotify/prefs"), Start: []string{p}})
	}
	if fileExists("/snap/bin/spotify") {
		r = append(r, Install{Prefs: home("snap/spotify/current/.config/spotify/prefs"), Start: []string{"/snap/bin/spotify"}})
	}
	for _, d := range []string{"/var/lib/flatpak/app/com.spotify.Client", home(".local/share/flatpak/app/com.spotify.Client")} {
		if fileExists(d) {
			r = append(r, Install{Prefs: home(".var/app/com.spotify.Client/config/spotify/prefs"), Start: []string{"flatpak", "run", "com.spotify.Client"}})
			break
		}
	}
	return
}

func spotifyRunning() bool { _, err := quiet("pgrep", "-x", "spotify"); return err == nil }
func askSpotifyToQuit()    { quiet("pkill", "-TERM", "-x", "spotify") }
func killSpotify()         { quiet("pkill", "-KILL", "-x", "spotify") }

func desktopFile() string {
	return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "autostart/spotify-life.desktop")
}
func autostartOn() bool { return fileExists(desktopFile()) }

func setAutostart(on bool, exe string) error {
	menu := filepath.Join(xdg("XDG_DATA_HOME", ".local/share"), "applications/spotify-life.desktop")
	if !on {
		os.Remove(desktopFile())
		os.Remove(menu)
		return nil
	}
	e := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(exe) + `"`
	for p, arg := range map[string]string{desktopFile(): " run", menu: ""} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte("[Desktop Entry]\nType=Application\nName=Spotify Life\nComment=Proxy for Spotify only\nExec="+e+arg+"\nIcon=network-vpn\nTerminal=false\nCategories=Network;\n"), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func startDaemon(exe string) error { return launch(exe, "run") }

// restartSelf starts the program anew in place: the right to open port 443 is given to the file, so it applies from the next start.
func restartSelf(a *App) {
	if exe, err := os.Executable(); err == nil {
		syscall.Exec(exe, os.Args, os.Environ())
	}
	a.listenSNI()
}

func elevate(exe, arg string) error {
	if _, err := exec.LookPath("pkexec"); err != nil {
		return errors.New("no_pkexec")
	}
	out, err := quiet("pkexec", exe, "hosts", arg)
	if err != nil {
		return errors.New(strings.TrimSpace(out + " " + err.Error()))
	}
	return nil
}

// afterHosts runs as root: lets the program, and only it, open port 443.
func afterHosts(on bool) error {
	exe, err := os.Executable()
	if err != nil || !on {
		return err
	}
	for _, p := range []string{"setcap", "/sbin/setcap", "/usr/sbin/setcap"} {
		if _, err := exec.LookPath(p); err == nil {
			_, err = quiet(p, "cap_net_bind_service=+ep", exe)
			return err
		}
	}
	return errors.New("no setcap: install libcap2-bin (Debian, Ubuntu) or libcap (Fedora, Arch)")
}

func findChromium() []string {
	def, _ := quiet("xdg-settings", "get", "default-web-browser")
	list := []string{"google-chrome", "google-chrome-stable", "google-chrome-unstable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser", "vivaldi"}
	for _, n := range append([]string{strings.TrimSuffix(strings.TrimSpace(def), ".desktop")}, list...) {
		for _, k := range list {
			if n == k {
				if p, err := exec.LookPath(n); err == nil {
					return []string{p}
				}
			}
		}
	}
	return nil
}

func russian() bool {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			return strings.HasPrefix(v, "ru")
		}
	}
	return false
}
