package main

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web/index.html
var page []byte

//go:embed web/browser.html
var browserPage []byte

func (a *App) uiURL() string { return "http://" + uiAddr + "/#" + a.token }

func (a *App) serveUI(l net.Listener) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("spotify-life " + version)) })
	html := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Cache-Control", "no-store")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'")
			io.WriteString(w, body)
		})
	}
	html("/{$}", string(page))
	html("/browser", string(browserPage)) // holds nothing private, so it needs no key
	api := func(path string, f func(r *http.Request) error) {
		mux.HandleFunc("POST /api/"+path, func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Token")), []byte(a.token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			var out struct {
				Err   string `json:"err"`
				State State  `json:"state"`
			}
			if err := f(r); err != nil {
				out.Err = errCode(err)
			}
			out.State = a.state()
			a.changed()
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(out)
		})
	}
	api("state", func(*http.Request) error { return nil })
	api("check", func(*http.Request) error { a.check(); return nil })
	api("reload", func(*http.Request) error { a.setUpstream(loadUpstream(), Check{}); go a.check(); return nil })
	api("proxy", func(r *http.Request) error {
		var in struct{ Proxy string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			return errFormat
		}
		up, err := ParseUpstream(in.Proxy)
		if err != nil {
			return err
		}
		up, ck := detect(up)
		if !ck.OK {
			return codeError(ck.Err) // a proxy that does not work is not saved
		}
		if err := saveUpstream(up); err != nil {
			return err
		}
		a.setUpstream(up, ck)
		a.log("proxy changed, Spotify sees " + ck.Country)
		return nil
	})
	api("connect", func(*http.Request) error {
		if len(spotifyInstalls()) == 0 {
			return codeError("no_spotify")
		}
		a.spot.Lock()
		defer a.spot.Unlock()
		stopSpotify()
		if err := setSpotify(true); err != nil {
			return err
		}
		setWish(true)
		startSpotify()
		return nil
	})
	api("strict", func(r *http.Request) error {
		var in struct{ On bool }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			return errFormat
		}
		if strictOn() == in.On && !(in.On && hostsStale()) {
			restartSelf(a)
			return nil
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		arg := "off"
		if in.On {
			if arg = "on"; !strictOn() && portBusy() {
				return codeError("port") // with the hosts file changed, Spotify login would stop working
			}
		}
		err = elevate(exe, arg)
		if strictOn() != in.On || (in.On && hostsStale()) {
			if err != nil {
				a.log("hosts " + arg + ": " + err.Error())
			}
			return codeError("no_rights")
		}
		if osName == "linux" {
			go func() { time.Sleep(300 * time.Millisecond); restartSelf(a) }()
			return nil
		}
		restartSelf(a)
		return nil
	})
	api("window", func(r *http.Request) error {
		var in struct{ Link string }
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			return codeError("bad_link")
		}
		if in.Link == "" {
			return openBrowser(startPage)
		}
		u, err := spotifyLink(in.Link)
		if err != nil {
			return err
		}
		return openBrowser(u)
	})
	api("browser", func(*http.Request) error { go fetchBrowser(a.log); time.Sleep(50 * time.Millisecond); return nil })
	api("quit", func(*http.Request) error {
		a.log("switched off")
		go func() { time.Sleep(200 * time.Millisecond); os.Exit(0) }()
		return nil
	})
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != uiAddr { // a foreign site pointed at this address
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})}
	srv.Serve(l)
}

type codeError string

func (e codeError) Error() string { return string(e) }

func (a *App) setUpstream(up Upstream, ck Check) {
	a.mu.Lock()
	a.up, a.last = up, ck
	a.mu.Unlock()
	a.changed()
}
