package main

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Upstream is the proxy the user bought: an HTTP proxy or a SOCKS5 proxy, with or without a login.
type Upstream struct {
	Kind string `json:"kind"` // "http" or "socks5"; empty means "find out"
	Addr string `json:"addr"` // host:port
	User string `json:"user"`
	Pass string `json:"pass"`
}

var (
	errFormat      = errors.New("bad_format")
	errAuth        = errors.New("auth")
	errUnreachable = errors.New("unreachable")
	errRefused     = errors.New("refused")
	errNotSet      = errors.New("not_set")
)

const dialTimeout = 10 * time.Second

// ParseUpstream understands scheme://user:pass@host:port, user:pass@host:port, host:port:user:pass and host:port.
func ParseUpstream(s string) (Upstream, error) {
	var u Upstream
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "://"); i >= 0 {
		switch strings.ToLower(s[:i]) {
		case "http":
			u.Kind = "http"
		case "socks", "socks5", "socks5h":
			u.Kind = "socks5"
		default:
			return u, errFormat
		}
		s = strings.TrimSuffix(s[i+3:], "/")
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return u, errFormat
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		cred := s[:i]
		s = s[i+1:]
		var ok bool
		if u.User, u.Pass, ok = strings.Cut(cred, ":"); !ok || u.User == "" {
			return u, errFormat
		}
		if u.Kind != "" { // a real URL may carry an escaped login
			if v, err := url.PathUnescape(u.User); err == nil {
				u.User = v
			}
			if v, err := url.PathUnescape(u.Pass); err == nil {
				u.Pass = v
			}
		}
	} else if p := strings.SplitN(s, ":", 4); len(p) == 4 && !strings.HasPrefix(s, "[") {
		s, u.User, u.Pass = p[0]+":"+p[1], p[2], p[3]
	}
	host, port, err := net.SplitHostPort(s)
	if err != nil || host == "" {
		return u, errFormat
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return u, errFormat
	}
	u.Addr = net.JoinHostPort(host, port)
	return u, nil
}

// Masked is what may be shown on screen: never the password.
func (u Upstream) Masked() string {
	if u.Addr == "" {
		return ""
	}
	s := u.Kind + "://"
	if u.User != "" {
		s += u.User + ":•••@"
	}
	return s + u.Addr
}

func (u Upstream) basic() string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User+":"+u.Pass))
}

func (u Upstream) dial() (net.Conn, error) {
	c, err := (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).Dial("tcp", u.Addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errUnreachable, err)
	}
	return c, nil
}

// writeSplit sends the first bytes separately: some providers silently drop
// a connection whose first packet holds a complete "CONNECT host:443" request.
func writeSplit(c net.Conn, b []byte) error {
	if len(b) > 4 {
		if _, err := c.Write(b[:4]); err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
		b = b[4:]
	}
	_, err := c.Write(b)
	return err
}

// Tunnel opens a TCP connection to target ("host:port") through the proxy. The name is resolved by the proxy.
func (u Upstream) Tunnel(target string) (net.Conn, error) {
	c, err := u.dial()
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(20 * time.Second))
	if u.Kind == "socks5" {
		err = u.socks(c, target)
	} else {
		err = u.connect(c, target)
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

func (u Upstream) connect(c net.Conn, target string) error {
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if u.User != "" {
		req += "Proxy-Authorization: " + u.basic() + "\r\n"
	}
	if err := writeSplit(c, []byte(req+"\r\n")); err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	// Byte by byte, so nothing that belongs to the tunnel is swallowed.
	var head []byte
	one := make([]byte, 1)
	for !strings.HasSuffix(string(head), "\r\n\r\n") {
		if len(head) > 16384 {
			return errRefused
		}
		if _, err := io.ReadFull(c, one); err != nil {
			return fmt.Errorf("%w: %v", errUnreachable, err)
		}
		head = append(head, one[0])
	}
	resp, err := http.ReadResponse(bufio.NewReader(strings.NewReader(string(head))), &http.Request{Method: "CONNECT"})
	if err != nil {
		return errRefused
	}
	switch {
	case resp.StatusCode == 407 || resp.StatusCode == 401:
		return errAuth
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("%w: HTTP %d", errRefused, resp.StatusCode)
	}
	return nil
}

func (u Upstream) socks(c net.Conn, target string) error {
	host, ps, err := net.SplitHostPort(target)
	if err != nil || len(host) > 255 {
		return errFormat
	}
	port, err := strconv.Atoi(ps)
	if err != nil || port < 1 || port > 65535 {
		return errFormat
	}
	if len(u.User) > 255 || len(u.Pass) > 255 {
		return errAuth
	}
	hello := []byte{5, 1, 0}
	if u.User != "" {
		hello = []byte{5, 2, 0, 2}
	}
	if _, err := c.Write(hello); err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	if b[0] != 5 {
		return errRefused
	}
	switch b[1] {
	case 0:
	case 2:
		if u.User == "" {
			return errAuth
		}
		m := append([]byte{1, byte(len(u.User))}, u.User...)
		m = append(append(m, byte(len(u.Pass))), u.Pass...)
		if _, err := c.Write(m); err != nil {
			return errUnreachable
		}
		if _, err := io.ReadFull(c, b[:2]); err != nil || b[1] != 0 {
			return errAuth
		}
	default:
		return errAuth
	}
	m := append([]byte{5, 1, 0, 3, byte(len(host))}, host...)
	m = binary.BigEndian.AppendUint16(m, uint16(port))
	if _, err := c.Write(m); err != nil {
		return errUnreachable
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return fmt.Errorf("%w: %v", errUnreachable, err)
	}
	if b[1] != 0 {
		return fmt.Errorf("%w: SOCKS %d", errRefused, b[1])
	}
	n := 0
	switch b[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return errUnreachable
		}
		n = int(b[0])
	default:
		return errRefused
	}
	if _, err := io.ReadFull(c, b[:n+2]); err != nil {
		return errUnreachable
	}
	return nil
}
