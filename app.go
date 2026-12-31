package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

type Check struct {
	OK      bool      `json:"ok"`
	Country string    `json:"country"` // two letters, as Spotify itself sees the proxy
	Err     string    `json:"err"`
	Ms      int64     `json:"ms"`
	At      time.Time `json:"at"`
}

type App struct {
	mu     sync.Mutex
	up     Upstream
	last   Check
	logs   []string
	token  string
	sni    []net.Listener
	sniErr string
	kick   chan struct{}
	change func()     // repaints the tray icon
	spot   sync.Mutex // one change of Spotify at a time
}

func (a *App) upstream() Upstream { a.mu.Lock(); defer a.mu.Unlock(); return a.up }

func (a *App) tunnel(up Upstream, target string) (net.Conn, error) {
	if up.Addr == "" {
		return nil, errNotSet
	}
	c, err := up.Tunnel(target)
	if err != nil && errors.Is(err, errUnreachable) {
		c, err = up.Tunnel(target) // one more try: rented proxies drop single connections
	}
	if err != nil && (errors.Is(err, errUnreachable) || errors.Is(err, errAuth)) {
		select { // look at the proxy now, not in five minutes
		case a.kick <- struct{}{}:
		default:
		}
	}
	return c, err
}

func (a *App) logConn(target string, up, down int64, start time.Time, err error) {
	s := fmt.Sprintf("%s up=%d down=%d %.1fs", target, up, down, time.Since(start).Seconds())
	if err != nil {
		s += " " + err.Error()
	}
	a.log(s)
}

func (a *App) log(s string) {
	s = time.Now().Format("2006-01-02 15:04:05 ") + s
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = append(a.logs, s)
	if len(a.logs) > 200 {
		a.logs = a.logs[len(a.logs)-200:]
	}
	p := filepath.Join(dataDir(), "spotify-life.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 500_000 {
		os.Rename(p, p+".old")
	}
	if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, s)
		f.Close()
	}
}

var marketRe = regexp.MustCompile(`^(?:https://www\.spotify\.com)?/([a-z]{2,3})(?:-[a-z]{2,4})?/`)

// marketFrom reads the country from the address Spotify redirects /premium/ to: /eg-ar/premium/ is Egypt.
func marketFrom(location string) (string, error) {
	m := marketRe.FindStringSubmatch(location)
	switch {
	case m == nil:
		return "", errors.New("no_country")
	case m[1] == "int":
		return "", errors.New("blocked")
	}
	return m[1], nil
}

func errCode(err error) string {
	for _, e := range []error{errFormat, errAuth, errUnreachable, errRefused, errNotSet} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return err.Error()
}

// probe asks Spotify, through the proxy, which country it sees.
func probe(up Upstream) Check {
	start := time.Now()
	ck := Check{}
	var tunnelErr error
	tr := &http.Transport{
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 15 * time.Second,
		Dial: func(_, addr string) (net.Conn, error) {
			c, err := up.Tunnel(addr)
			tunnelErr = err
			return c, err
		},
	}
	cl := &http.Client{Transport: tr, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", "https://www.spotify.com/premium/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := cl.Do(req)
	ck.Ms, ck.At = time.Since(start).Milliseconds(), time.Now()
	if err != nil {
		if tunnelErr != nil {
			err = tunnelErr
		} else {
			err = errUnreachable
		}
		ck.Err = errCode(err)
		return ck
	}
	resp.Body.Close()
	ck.Country, err = marketFrom(resp.Header.Get("Location"))
	if err != nil {
		ck.Err = err.Error()
		return ck
	}
	ck.OK = true
	return ck
}

// detect finds the proxy type when the user did not give one.
func detect(up Upstream) (Upstream, Check) {
	if up.Kind != "" {
		return up, probe(up)
	}
	a, b := up, up
	a.Kind, b.Kind = "http", "socks5"
	ch := make(chan Check, 1)
	go func() { ch <- probe(b) }()
	ca := probe(a)
	if ca.OK {
		return a, ca
	}
	if cb := <-ch; cb.OK || (cb.Err != errUnreachable.Error() && ca.Err == errUnreachable.Error()) {
		return b, cb
	}
	return a, ca
}

func (a *App) check() Check {
	up := a.upstream()
	if up.Addr == "" {
		return Check{Err: errNotSet.Error()}
	}
	ck := probe(up)
	a.mu.Lock()
	if a.up == up {
		a.last = ck
	}
	a.mu.Unlock()
	a.changed()
	return ck
}

func (a *App) changed() {
	if a.change != nil {
		a.change()
	}
}

// watch keeps the status fresh: every five minutes when all is well, every thirty seconds when not.
func (a *App) watch() {
	for {
		wait := 5 * time.Minute
		if ck := a.check(); !ck.OK {
			wait = 30 * time.Second
		}
		time.Sleep(5 * time.Second)
		select {
		case <-a.kick:
		default:
		}
		select {
		case <-a.kick:
		case <-time.After(wait):
		}
	}
}

// listenSNI opens port 443 on this computer while the hosts file sends Spotify names here, and closes it otherwise.
func (a *App) listenSNI() {
	on := strictOn()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !on {
		for _, l := range a.sni {
			l.Close()
		}
		a.sni, a.sniErr = nil, ""
		return
	}
	if len(a.sni) > 0 {
		return
	}
	a.sniErr = ""
	for _, ad := range sniAddrs {
		l, err := net.Listen(ad[0], ad[1])
		if err != nil {
			if ad[0] == "tcp4" {
				a.sniErr = err.Error()
			}
			continue
		}
		a.sni = append(a.sni, l)
		go a.serveSNI(l)
	}
}

// portBusy tells whether another program already holds port 443. No rights is a different matter: Linux gives them later.
func portBusy() bool {
	l, err := net.Listen(sniAddrs[0][0], sniAddrs[0][1])
	if err == nil {
		l.Close()
		return false
	}
	return !errors.Is(err, os.ErrPermission) || portAnswers()
}

func portAnswers() bool {
	c, err := net.DialTimeout("tcp4", "127.0.0.1:443", time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

type State struct {
	Version  string   `json:"version"`
	OS       string   `json:"os"`
	Proxy    string   `json:"proxy"`
	Check    Check    `json:"check"`
	Strict   bool     `json:"strict"`
	Stale    bool     `json:"stale"` // the hosts block misses names this version knows
	SniErr   string   `json:"sniErr"`
	Spotify  bool     `json:"spotify"` // installed
	Applied  bool     `json:"applied"` // Spotify's own setting points here
	Level    string   `json:"level"`   // ok, warn, bad, idle
	Log      []string `json:"log"`
	AutoRuns bool     `json:"autoruns"`
	Browser  Fetch    `json:"browser"`
}

func (a *App) state() State {
	a.mu.Lock()
	s := State{Version: version, OS: osName, Proxy: a.up.Masked(), Check: a.last, SniErr: a.sniErr}
	n := len(a.logs) - 40
	if n < 0 {
		n = 0
	}
	s.Log = append([]string{}, a.logs[n:]...)
	a.mu.Unlock()
	s.Strict, s.Stale = strictOn(), hostsStale()
	s.Browser = fetchState()
	in := spotifyInstalls()
	s.Spotify, s.Applied = len(in) > 0, applied(in)
	s.AutoRuns = autostartOn()
	switch {
	case s.Proxy == "":
		s.Level = "idle"
	case s.Check.At.IsZero():
		s.Level = "idle"
	case !s.Check.OK:
		s.Level = "bad"
	case !s.Applied || !s.Strict || s.Stale || s.SniErr != "":
		s.Level = "warn"
	default:
		s.Level = "ok"
	}
	return s
}
