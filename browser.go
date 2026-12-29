package main

import "path/filepath"

// openLogin opens a separate, empty browser window that goes through the proxy.
// It is for people without administrator rights; otherwise the ordinary browser is fine.
func openLogin() error {
	b := findChromium()
	if len(b) == 0 {
		return errNoBrowser
	}
	return launch(append(b,
		"--user-data-dir="+filepath.Join(dataDir(), "login-profile"),
		"--proxy-server=http://"+proxyAddr,
		"--disable-quic", "--no-first-run", "--no-default-browser-check",
		"--disable-features=CalculateNativeWinOcclusion", "--new-window",
		"https://accounts.spotify.com/login")...)
}
