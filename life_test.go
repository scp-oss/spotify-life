package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	good := map[string]Upstream{
		"u:p@1.2.3.4:80":                  {"", "1.2.3.4:80", "u", "p"},
		" http://u:p%40x@h.example:8080/": {"http", "h.example:8080", "u", "p@x"},
		"socks5://h:1080":                 {"socks5", "h:1080", "", ""},
		"1.2.3.4:80:u:p:q":                {"", "1.2.3.4:80", "u", "p:q"},
		"u:p@w:x@h:1":                     {"", "h:1", "u", "p@w:x"},
		"h:3128":                          {"", "h:3128", "", ""},
		"u:p%20@h:1":                      {"", "h:1", "u", "p%20"},
	}
	for s, w := range good {
		if g, err := ParseUpstream(s); err != nil || g != w {
			t.Errorf("%q: %+v %v", s, g, err)
		}
	}
	for _, s := range []string{"", "h", "h:0", "h:99999", "ftp://h:1", "a b@h:1", ":80", "u@h:1"} {
		if g, err := ParseUpstream(s); err == nil {
			t.Errorf("%q accepted: %+v", s, g)
		}
	}
	if m := (Upstream{"http", "h:1", "u", "secret"}).Masked(); strings.Contains(m, "secret") {
		t.Error(m)
	}
}

func TestMarket(t *testing.T) {
	for s, w := range map[string]string{"/eg-ar/premium/": "eg", "https://www.spotify.com/us/premium/": "us", "/de-en/premium/": "de"} {
		if g, err := marketFrom(s); g != w || err != nil {
			t.Error(s, g, err)
		}
	}
	if _, err := marketFrom("https://www.spotify.com/int/why-not-available/"); err == nil || err.Error() != "blocked" {
		t.Error(err)
	}
	if _, err := marketFrom(""); err == nil {
		t.Error("empty accepted")
	}
}

func TestHosts(t *testing.T) {
	for _, o := range []string{"", "127.0.0.1 localhost\n", "127.0.0.1 localhost\r\n# x\r\n", "1.1.1.1 no-newline"} {
		on := editHosts([]byte(o), true)
		if !bytes.HasPrefix(on, []byte(o)) || bytes.Count(on, []byte(hostsBegin)) != 1 {
			t.Errorf("%q -> %q", o, on)
		}
		if again := editHosts(on, true); !bytes.Equal(again, on) {
			t.Errorf("not stable: %q", again)
		}
		if off := editHosts(on, false); strings.TrimRight(string(off), "\r\n") != strings.TrimRight(o, "\r\n") {
			t.Errorf("%q came back as %q", o, off)
		}
	}
	damaged := []byte("a\n" + hostsBegin + "\nb\n")
	if g := editHosts(damaged, false); !bytes.Equal(g, damaged) {
		t.Errorf("damaged block changed: %q", g)
	}
}

func TestPrefs(t *testing.T) {
	s := "a=1\r\nnetwork.proxy.addr=\"x:1@http\"\r\nnetwork.proxy.pass=\"z\"\r\nb=2\r\n"
	if g := editPrefs(s, []string{prefAddr}); g != "a=1\r\nb=2\r\n"+prefAddr+"\r\n" {
		t.Errorf("%q", g)
	}
	if l := proxyLines(s); len(l) != 2 {
		t.Error(l)
	}
}

// fakeProxy speaks HTTP CONNECT and SOCKS5 on two ports, wants a login, and sends every tunnel to dst.
func fakeProxy(t *testing.T, dst string) (httpAddr, socksAddr string) {
	serve := func(h func(c net.Conn, br *bufio.Reader) bool) string {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					br := bufio.NewReader(c)
					if h(c, br) {
						u, err := net.Dial("tcp", dst)
						if err == nil {
							defer u.Close()
							pump(c, br, u)
						}
					}
				}()
			}
		}()
		return l.Addr().String()
	}
	httpAddr = serve(func(c net.Conn, br *bufio.Reader) bool {
		r, err := http.ReadRequest(br)
		if err != nil {
			return false
		}
		if r.Header.Get("Proxy-Authorization") != (Upstream{User: "u", Pass: "p"}).basic() {
			io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n")
			return false
		}
		if r.Method != "CONNECT" {
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\nplain")
			return false
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		return true
	})
	socksAddr = serve(func(c net.Conn, br *bufio.Reader) bool {
		b := make([]byte, 300)
		io.ReadFull(br, b[:2])
		if b[0] != 5 {
			return false
		}
		io.ReadFull(br, b[:b[1]])
		c.Write([]byte{5, 2})
		io.ReadFull(br, b[:2])
		n := int(b[1])
		io.ReadFull(br, b[:n+1])
		user, pl := string(b[:n]), int(b[n])
		io.ReadFull(br, b[:pl])
		if user != "u" || string(b[:pl]) != "p" {
			c.Write([]byte{1, 1})
			return false
		}
		c.Write([]byte{1, 0})
		io.ReadFull(br, b[:5])
		n = int(b[4])
		io.ReadFull(br, b[:n+2])
		_ = binary.BigEndian.Uint16(b[n:])
		c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
		return true
	})
	return
}

func testApp(t *testing.T, up Upstream) (*App, string) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	a := &App{up: up, kick: make(chan struct{}, 1), token: "tok"}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go a.serveProxy(l)
	return a, l.Addr().String()
}

func TestTunnel(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", 1<<16) // 1 MB
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if len(b) != len(big) {
			t.Errorf("server got %d bytes", len(b))
		}
		io.WriteString(w, big)
	}))
	defer web.Close()
	h, s := fakeProxy(t, web.Listener.Addr().String())
	for _, up := range []Upstream{{"http", h, "u", "p"}, {"socks5", s, "u", "p"}} {
		_, addr := testApp(t, up)
		pu, _ := url.Parse("http://" + addr)
		cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
		r, err := cl.Post("https://any.spotify.com/", "text/plain", strings.NewReader(big))
		if err != nil {
			t.Fatal(up.Kind, err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(b) != big {
			t.Error(up.Kind, len(b))
		}
		bad := up
		bad.Pass = "wrong"
		if _, err := bad.Tunnel("a:443"); err != errAuth {
			t.Error(up.Kind, err)
		}
	}
	_, addr := testApp(t, Upstream{"http", h, "u", "p"})
	pu, _ := url.Parse("http://" + addr)
	r, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}).Get("http://x.example/")
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(r.Body); string(b) != "plain" {
		t.Errorf("%q", b)
	}
	if r, err := http.Get("http://" + addr + "/"); err != nil || r.StatusCode != 400 {
		t.Error("direct request must be refused", r, err)
	}
}

func TestSNI(t *testing.T) {
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hi") }))
	defer web.Close()
	h, _ := fakeProxy(t, web.Listener.Addr().String())
	a, _ := testApp(t, Upstream{"http", h, "u", "p"})
	l, _ := net.Listen("tcp4", "127.0.0.1:0")
	defer l.Close()
	go a.serveSNI(l)
	get := func(name string) (string, error) {
		cl := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: name}}}
		r, err := cl.Get("https://" + l.Addr().String())
		if err != nil {
			return "", err
		}
		b, _ := io.ReadAll(r.Body)
		return string(b), nil
	}
	if s, err := get("accounts.spotify.com"); s != "hi" {
		t.Error(s, err)
	}
	for _, n := range []string{"example.com", "notspotify.com", "spotify.com.evil.org"} {
		if s, err := get(n); err == nil {
			t.Error(n, "passed:", s)
		}
	}
}

func TestIcon(t *testing.T) {
	for l := range levelColor {
		if len(iconBytes(l)) < 200 || len(ico(drawIcon(l, 32))) != 22+40+32*32*4+4*32 {
			t.Error(l)
		}
	}
}

func TestUnzipRefusesOutside(t *testing.T) {
	f := filepath.Join(t.TempDir(), "a.zip")
	o, _ := os.Create(f)
	z := zip.NewWriter(o)
	z.Create("../evil")
	z.Close()
	o.Close()
	if unzip(f, filepath.Join(t.TempDir(), "x")) == nil {
		t.Fatal("a name outside the folder was accepted")
	}
}

func TestIconFile(t *testing.T) {
	if p := os.Getenv("ICON_OUT"); p != "" {
		f, _ := os.Create(p)
		png.Encode(f, drawIcon("ok", 256))
		f.Close()
	}
}

func TestSpotifyLink(t *testing.T) {
	for _, s := range []string{"https://accounts.spotify.com/en/login?continue=https%3A%2F%2Faccounts.spotify.com%2Foauth2%2Fv2%2Fauth", " https://open.spotify.com/ \n", "https://Accounts.Spotify.com/authorize?a=b"} {
		if _, err := spotifyLink(s); err != nil {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "spotify", "--no-sandbox", "http://accounts.spotify.com/", "https://accounts.spotify.com.example/", "https://evilspotify.com/",
		"https://accounts.spotify.com@example.com/", "https://u:p@accounts.spotify.com/", "https://accounts.spotify.com:8443/", "javascript:alert(1)//.spotify.com", "file:///etc/passwd"} {
		if u, err := spotifyLink(s); err == nil {
			t.Errorf("%q accepted as %q", s, u)
		}
	}
}

func TestStaleHosts(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		now := editHosts([]byte("127.0.0.1 localhost"+nl), true)
		old := bytes.Replace(now, []byte("127.0.0.1 dealer.g2.spotify.com"+nl), nil, 1)
		if missingNames(now) || !missingNames(old) || missingNames([]byte("127.0.0.1 localhost"+nl)) {
			t.Error("wrong answer for an older block")
		}
		if again := editHosts(old, true); !bytes.Equal(again, now) {
			t.Errorf("update gave %q", again)
		}
	}
}
