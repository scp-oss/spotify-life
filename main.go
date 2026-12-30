// Spotify Life sends the Spotify app, and nothing else on the computer, through a proxy you choose.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var version = "dev"

var errNoBrowser = errors.New("no_browser")

const usage = `Spotify Life ` + `- a proxy for the Spotify app only

  spotify-life              install for this user, start, open the settings page
  spotify-life set          read the proxy from standard input (login:password@host:port) and save it
  spotify-life check        ask Spotify which country it sees through the proxy
  spotify-life status       show the current state
  spotify-life uninstall    put everything back and remove the program
  spotify-life run          the background part (add --no-tray to hide the icon)
`

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func installed() string { return filepath.Join(dataDir(), exeName()) }

func main() {
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	if cmd != "" && cmd != "run" {
		attachConsole()
	}
	var err error
	switch cmd {
	case "":
		err = setup()
	case "run":
		if !has("--child") {
			var pass []string
			if has("--no-tray") {
				pass = []string{"--no-tray"}
			}
			if code, ok := supervise(pass); ok {
				os.Exit(code)
			}
		}
		err = daemon(!has("--no-tray"))
	case "set":
		err = cmdSet()
	case "check":
		ck := probe(loadUpstream())
		if fmt.Printf("ok=%v country=%s %d ms %s\n", ck.OK, strings.ToUpper(ck.Country), ck.Ms, ck.Err); !ck.OK {
			os.Exit(1)
		}
	case "status":
		in := spotifyInstalls()
		fmt.Printf("version   %s\nproxy     %s\nrunning   %v\nspotify   found=%v connected=%v\nstrict    %v\nautostart %v\n",
			version, loadUpstream().Masked(), alive(), len(in) > 0, applied(in), strictOn(), autostartOn())
	case "hosts": // internal, runs with administrator rights
		on := len(os.Args) > 2 && os.Args[2] == "on"
		if err = afterHosts(on); err == nil {
			err = writeHosts(on)
		}
	case "open": // Windows calls this for a link when there is no other browser
		if len(os.Args) > 2 {
			err = openLink(os.Args[2])
		}
	case "uninstall":
		err = uninstall()
	case "version", "--version", "-v":
		fmt.Println(version)
	default:
		fmt.Print(usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func has(flag string) bool {
	for _, a := range os.Args[1:] {
		if a == flag {
			return true
		}
	}
	return false
}

func alive() bool {
	c := http.Client{Timeout: time.Second}
	r, err := c.Get("http://" + uiAddr + "/ping")
	if err != nil {
		return false
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
	return strings.HasPrefix(string(b), "spotify-life ")
}

func quitDaemon() {
	if alive() {
		callDaemon("quit")
		for i := 0; i < 30 && alive(); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func callDaemon(path string) {
	r, _ := http.NewRequest("POST", "http://"+uiAddr+"/api/"+path, strings.NewReader("{}"))
	r.Header.Set("X-Token", uiToken())
	if resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(r); err == nil {
		resp.Body.Close()
	}
}

// setup copies the program to the user's own folder, turns on autostart, starts it and opens the settings page.
func setup() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if s, err := filepath.EvalSymlinks(self); err == nil {
		self = s
	}
	dst := installed()
	if self != dst {
		quitDaemon()
		b, err := os.ReadFile(self)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dataDir(), 0o700); err != nil {
			return err
		}
		tmp := dst + ".new"
		if err := os.WriteFile(tmp, b, 0o755); err != nil {
			return err
		}
		for i := 0; ; i++ { // the old copy may need a moment to close
			if err = os.Rename(tmp, dst); err == nil {
				break
			}
			if i == 30 {
				return err
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	integrate(dst, true)
	if !alive() {
		if err := setAutostart(true, dst); err != nil {
			return err
		}
		if err := startDaemon(dst); err != nil {
			return err
		}
		for i := 0; i < 50 && !alive(); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !alive() {
		return errors.New("the background part did not start, see " + filepath.Join(dataDir(), "spotify-life.log"))
	}
	fmt.Println("Spotify Life is running. Settings: http://" + uiAddr)
	if os.Getenv("SPOTIFY_LIFE_NO_BROWSER") == "" {
		openURL("http://" + uiAddr + "/#" + uiToken())
	}
	return nil
}

func cmdSet() error {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	up, err := ParseUpstream(line)
	if err != nil {
		return err
	}
	up, ck := detect(up)
	if !ck.OK {
		return errors.New(ck.Err)
	}
	if err := saveUpstream(up); err != nil {
		return err
	}
	fmt.Printf("%s: Spotify sees %s\n", up.Masked(), strings.ToUpper(ck.Country))
	if alive() {
		callDaemon("reload")
	}
	return nil
}

func daemon(tray bool) error {
	os.MkdirAll(dataDir(), 0o700)
	ui, err := net.Listen("tcp4", uiAddr)
	if err != nil {
		if alive() {
			return nil // already running
		}
		return err
	}
	a := &App{up: loadUpstream(), token: uiToken(), kick: make(chan struct{}, 1)}
	px, err := net.Listen("tcp4", proxyAddr)
	if err != nil {
		a.log("cannot listen on " + proxyAddr + ": " + err.Error())
		return err
	}
	a.log("started " + version)
	a.listenSNI()
	go a.serveProxy(px)
	go a.serveUI(ui)
	go a.watch()
	go a.keep()
	if tray {
		runTray(a)
		return nil
	}
	select {}
}

// uninstall puts back Spotify's own settings and the hosts file, then removes everything the program created.
func uninstall() error {
	if strictOn() {
		exe := installed()
		if !fileExists(exe) {
			exe, _ = os.Executable()
		}
		if err := elevate(exe, "off"); err != nil || strictOn() {
			return errors.New("could not clean the hosts file, nothing was removed")
		}
	}
	run := spotifyRunning()
	stopSpotify()
	if err := setSpotify(false); err != nil {
		return err
	}
	quitDaemon()
	setAutostart(false, "")
	d := dataDir()
	integrate("", false)
	for _, n := range []string{"proxy.json", "ui.token", "spotify-life.log", "spotify-life.log.old", "connected", "crash.log", "browser.zip"} {
		os.Remove(filepath.Join(d, n))
	}
	closeWindows()
	for _, n := range []string{"login-profile", "settings-profile", "browser", "browser.new"} {
		os.RemoveAll(filepath.Join(d, n))
	}
	removeProgram(installed())
	if run {
		startSpotify()
	}
	fmt.Println("Removed.")
	return nil
}
