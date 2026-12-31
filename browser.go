package main

import (
	"archive/zip"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// startPage is where the Spotify browser opens: a field for the login link, the web player and login.
const startPage = "http://" + uiAddr + "/browser"

func ownBrowserDir() string { return filepath.Join(dataDir(), "browser") }

// Paths inside the "Chrome for Testing" archives. Google keeps them for every stable version.
var ownBrowserPath = map[string][2]string{
	"windows/amd64": {"win64", `chrome-win64\chrome.exe`},
	"windows/arm64": {"win64", `chrome-win64\chrome.exe`},
	"darwin/arm64":  {"mac-arm64", "chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"},
	"darwin/amd64":  {"mac-x64", "chrome-mac-x64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"},
}

// chromium returns the command of a Chromium browser: the user's own, or the one downloaded by this program.
func chromium() []string {
	if b := findChromium(); len(b) > 0 {
		return b
	}
	if p, ok := ownBrowserPath[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		if f := filepath.Join(ownBrowserDir(), p[1]); fileExists(f) {
			return []string{f}
		}
	}
	return nil
}

// openLink opens a web link in the downloaded browser: Spotify pages through the proxy, the rest directly.
func openLink(u string) error {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") {
		return errFormat
	}
	if h := p.Hostname(); h == "spotify.com" || strings.HasSuffix(h, ".spotify.com") {
		return openBrowser(p.String())
	}
	b := chromium()
	if len(b) == 0 {
		return errNoBrowser
	}
	return launch(append(b, "--user-data-dir="+filepath.Join(dataDir(), "settings-profile"), "--no-first-run", "--no-default-browser-check", p.String())...)
}

// spotifyLink checks a link the user pasted. Only Spotify's own pages are opened this way.
func spotifyLink(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !spotifyName(u.Hostname()) {
		return "", codeError("bad_link")
	}
	return u.String(), nil
}

// openBrowser opens the Spotify browser: a window with its own profile where every page goes through the proxy.
// Only addresses of this computer bypass it, so after login Spotify can hand the result to the app.
// The user's default browser, its profile and its settings stay as they are.
func openBrowser(u string) error {
	b := chromium()
	if len(b) == 0 {
		return errNoBrowser
	}
	if !strings.Contains(strings.ToLower(filepath.Base(b[0])), "brave") { // Brave gets the web player's decoder as a component
		b = append(b, "--disable-component-update")
	}
	return launch(append(b,
		"--user-data-dir="+filepath.Join(dataDir(), "login-profile"),
		"--proxy-server=http://"+proxyAddr,
		"--disable-quic", "--no-first-run", "--no-default-browser-check",
		"--disable-background-networking", "--disable-sync",
		"--disable-features=CalculateNativeWinOcclusion", "--window-size=1180,860",
		"--new-window", u)...)
}

// Fetch is the state of the browser download, for the settings page.
type Fetch struct {
	Have    bool   `json:"have"` // some Chromium browser can be used
	Can     bool   `json:"can"`  // there is a build to download for this system
	Busy    bool   `json:"busy"`
	Percent int    `json:"percent"`
	Err     string `json:"err"`
}

var fetch struct {
	sync.Mutex
	f Fetch
}

func fetchState() Fetch {
	fetch.Lock()
	f := fetch.f
	fetch.Unlock()
	f.Have = len(chromium()) > 0
	_, f.Can = ownBrowserPath[runtime.GOOS+"/"+runtime.GOARCH]
	return f
}

// fetchBrowser downloads the current stable Chrome for Testing from Google into this program's own folder.
func fetchBrowser(log func(string)) error {
	fetch.Lock()
	if fetch.f.Busy {
		fetch.Unlock()
		return nil
	}
	fetch.f = Fetch{Busy: true}
	fetch.Unlock()
	err := download(func(p int) { fetch.Lock(); fetch.f.Percent = p; fetch.Unlock() })
	fetch.Lock()
	fetch.f.Busy = false
	if err != nil {
		fetch.f.Err = "browser_get"
	}
	fetch.Unlock()
	if err != nil {
		log("browser download: " + err.Error())
		return codeError("browser_get")
	}
	log("browser downloaded")
	if err := offerHandler(); err != nil {
		log("link handler: " + err.Error())
	}
	return nil
}

func download(progress func(int)) error {
	p, ok := ownBrowserPath[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return errNoBrowser
	}
	cl := &http.Client{Timeout: 30 * time.Second}
	r, err := cl.Get("https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	var j struct {
		Channels map[string]struct {
			Downloads map[string][]struct{ Platform, URL string }
		}
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&j); err != nil {
		return err
	}
	u := ""
	for _, d := range j.Channels["Stable"].Downloads["chrome"] {
		if d.Platform == p[0] {
			u = d.URL
		}
	}
	if !strings.HasPrefix(u, "https://storage.googleapis.com/chrome-for-testing-public/") {
		return errors.New("no download for " + p[0])
	}
	if err := os.MkdirAll(dataDir(), 0o700); err != nil {
		return err
	}
	z := filepath.Join(dataDir(), "browser.zip")
	defer os.Remove(z)
	if err := getFile(u, z, progress); err != nil {
		return err
	}
	tmp := ownBrowserDir() + ".new"
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if osName == "darwin" { // the bundle holds symbolic links
		if out, err := quiet("ditto", "-xk", z, tmp); err != nil {
			return errors.New("unpack: " + out)
		}
	} else if err := unzip(z, tmp); err != nil {
		return err
	}
	if !fileExists(filepath.Join(tmp, p[1])) {
		return errors.New("the archive has no browser inside")
	}
	os.RemoveAll(ownBrowserDir())
	return os.Rename(tmp, ownBrowserDir())
}

func getFile(u, dst string, progress func(int)) error {
	r, err := (&http.Client{Timeout: time.Hour}).Get(u)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", r.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	h, done, buf := md5.New(), int64(0), make([]byte, 1<<17)
	for {
		n, err := r.Body.Read(buf)
		if n > 0 {
			if _, e := f.Write(buf[:n]); e != nil {
				return e
			}
			h.Write(buf[:n])
			if done += int64(n); r.ContentLength > 0 {
				progress(int(done * 100 / r.ContentLength))
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	for _, v := range r.Header.Values("X-Goog-Hash") { // guards against a broken download; the address itself is HTTPS
		for _, s := range strings.Split(v, ",") {
			if s, ok := strings.CutPrefix(strings.TrimSpace(s), "md5="); ok && s != base64.StdEncoding.EncodeToString(h.Sum(nil)) {
				return errors.New("checksum does not match")
			}
		}
	}
	return f.Close()
}

func unzip(src, dst string) error {
	z, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, e := range z.File {
		if !filepath.IsLocal(filepath.FromSlash(e.Name)) {
			return errors.New("bad name in the archive: " + e.Name)
		}
		p := filepath.Join(dst, filepath.FromSlash(e.Name))
		if e.FileInfo().IsDir() {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		in, err := e.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err == nil {
			_, err = io.Copy(out, in)
			if e := out.Close(); err == nil {
				err = e
			}
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
