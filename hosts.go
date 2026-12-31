package main

import (
	"bytes"
	"os"
	"strings"
)

const hostsBegin, hostsEnd = "# BEGIN spotify-life", "# END spotify-life"

// Names Spotify opens past its own proxy setting (dealer: instant updates and Spotify Connect),
// and the pages its Log in button opens in the ordinary browser.
var strictNames = func() []string {
	n := []string{"spotify.com", "www.spotify.com", "accounts.spotify.com", "challenge.spotify.com", "dealer.spotify.com", "dealer.g2.spotify.com"}
	for _, r := range []string{"gew1", "gew4", "gae2", "guc3", "gue1"} {
		n = append(n, r+"-dealer.spotify.com", r+"-dealer-ssl.spotify.com", r+"-dealer.g2.spotify.com")
	}
	return n
}()

// editHosts returns the hosts file with our block added or removed; every other byte stays as it was.
func editHosts(b []byte, on bool) []byte {
	for {
		i := bytes.Index(b, []byte(hostsBegin))
		if i < 0 {
			break
		}
		j := bytes.Index(b[i:], []byte(hostsEnd))
		if j < 0 {
			break // a damaged block: leave it alone
		}
		j += i + len(hostsEnd)
		if j < len(b) && b[j] == '\r' {
			j++
		}
		if j < len(b) && b[j] == '\n' {
			j++
		}
		b = append(append([]byte{}, b[:i]...), b[j:]...)
	}
	if !on {
		return b
	}
	nl := "\n"
	if bytes.Contains(b, []byte("\r\n")) || (osName == "windows" && !bytes.Contains(b, []byte("\n"))) {
		nl = "\r\n"
	}
	var s strings.Builder
	s.Write(b)
	if len(b) > 0 && b[len(b)-1] != '\n' {
		s.WriteString(nl)
	}
	s.WriteString(hostsBegin + nl)
	for _, n := range strictNames {
		s.WriteString("127.0.0.1 " + n + nl + "::1 " + n + nl)
	}
	s.WriteString(hostsEnd + nl)
	return []byte(s.String())
}

func strictOn() bool {
	b, err := os.ReadFile(hostsPath())
	return err == nil && bytes.Contains(b, []byte(hostsBegin)) && bytes.Contains(b, []byte(hostsEnd))
}

// hostsStale tells that the block was written by an older version and some names are missing from it.
func hostsStale() bool {
	b, err := os.ReadFile(hostsPath())
	return err == nil && missingNames(b)
}

func missingNames(b []byte) bool {
	i, j := bytes.Index(b, []byte(hostsBegin)), bytes.Index(b, []byte(hostsEnd))
	if i < 0 || j < i {
		return false
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(b[i:j]), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	for _, n := range strictNames {
		if !have["127.0.0.1 "+n] {
			return true
		}
	}
	return false
}

// writeHosts runs with administrator rights.
func writeHosts(on bool) error {
	old, err := os.ReadFile(hostsPath())
	if err != nil {
		return err
	}
	nw := editHosts(old, on)
	if bytes.Equal(old, nw) {
		return nil
	}
	f, err := os.OpenFile(hostsPath(), os.O_WRONLY, 0) // in place: keeps owner and permissions
	if err != nil {
		return err
	}
	if _, err = f.Write(nw); err == nil {
		err = f.Truncate(int64(len(nw)))
	}
	if e := f.Close(); err == nil {
		err = e
	}
	flushDNS()
	return err
}
