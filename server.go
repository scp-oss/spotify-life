package main

import (
	"bufio"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const (
	proxyAddr = "127.0.0.1:18425" // Spotify is pointed here
	uiAddr    = "127.0.0.1:18426" // settings page
)

// serveProxy is the HTTP proxy for Spotify. It listens on loopback only.
func (a *App) serveProxy(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go a.handleProxy(c)
	}
}

func (a *App) handleProxy(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(60 * time.Second))
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	if req.Method != http.MethodConnect && (!req.URL.IsAbs() || req.URL.Scheme != "http") {
		io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	up := a.upstream()
	target := req.Host
	if req.Method != http.MethodConnect {
		target = req.URL.Host
		if req.URL.Port() == "" {
			target = net.JoinHostPort(req.URL.Hostname(), "80")
		}
	}
	start := time.Now()
	var u net.Conn
	if req.Method == http.MethodConnect || up.Kind == "socks5" {
		u, err = a.tunnel(up, target)
	} else if up.Addr == "" {
		err = errNotSet
	} else {
		u, err = up.dial()
	}
	if err != nil {
		a.logConn(target, 0, 0, start, err)
		io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer u.Close()
	if req.Method == http.MethodConnect {
		if _, err := io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			return
		}
	} else {
		for k := range req.Header {
			if strings.HasPrefix(k, "Proxy-") {
				req.Header.Del(k)
			}
		}
		req.Close = true
		w := &firstWrite{Conn: u}
		if up.Kind == "socks5" {
			err = req.Write(w)
		} else {
			if up.User != "" {
				req.Header.Set("Proxy-Authorization", up.basic())
			}
			err = req.WriteProxy(w)
		}
		if err != nil {
			a.logConn(target, 0, 0, start, err)
			return
		}
	}
	upN, downN := pump(c, br, u)
	a.logConn(target, upN, downN, start, nil)
}

// firstWrite splits only the first write (see writeSplit).
type firstWrite struct {
	net.Conn
	done bool
}

func (f *firstWrite) Write(b []byte) (int, error) {
	if f.done {
		return f.Conn.Write(b)
	}
	f.done = true
	if err := writeSplit(f.Conn, b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// pump copies both ways and lets each direction finish on its own.
func pump(c net.Conn, cr io.Reader, u net.Conn) (up, down int64) {
	var upN atomic.Int64
	done := make(chan struct{})
	go func() {
		n, _ := io.Copy(u, cr)
		upN.Store(n)
		closeWrite(u)
		close(done)
	}()
	down, _ = io.Copy(c, u)
	closeWrite(c)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		c.Close()
		u.Close()
		<-done
	}
	return upN.Load(), down
}

func closeWrite(c net.Conn) {
	if t, ok := c.(*net.TCPConn); ok {
		t.CloseWrite()
	} else {
		c.Close()
	}
}

// serveSNI takes the connections that the hosts file sends to this computer.
// It never decrypts anything: it reads the server name from the TLS greeting and passes the bytes on through the proxy.
func (a *App) serveSNI(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if t, ok := c.RemoteAddr().(*net.TCPAddr); !ok || !t.IP.IsLoopback() {
			c.Close() // macOS lets us listen on 443 only on every address, so refuse strangers here
			continue
		}
		go a.handleSNI(c)
	}
}

func (a *App) handleSNI(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
	name, hello := readServerName(c)
	c.SetReadDeadline(time.Time{})
	if !spotifyName(name) {
		return
	}
	start, target := time.Now(), name+":443"
	u, err := a.tunnel(a.upstream(), target)
	if err != nil {
		a.logConn(target, 0, 0, start, err)
		return
	}
	defer u.Close()
	if _, err := u.Write(hello); err != nil {
		return
	}
	up, down := pump(c, c, u)
	a.logConn(target, up+int64(len(hello)), down, start, nil)
}

func spotifyName(n string) bool {
	n = strings.ToLower(n)
	return n == "spotify.com" || strings.HasSuffix(n, ".spotify.com")
}

// readServerName returns the name from the TLS ClientHello and every byte read so far.
func readServerName(c net.Conn) (string, []byte) {
	r := &recorder{Conn: c}
	var name string
	stop := errors.New("stop")
	tls.Server(r, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		name = h.ServerName
		return nil, stop
	}}).Handshake()
	return name, r.buf
}

type recorder struct {
	net.Conn
	buf []byte
}

func (r *recorder) Read(b []byte) (int, error) {
	n, err := r.Conn.Read(b)
	r.buf = append(r.buf, b[:n]...)
	return n, err
}
func (r *recorder) Write(b []byte) (int, error) { return len(b), nil } // the alert must not reach the client
