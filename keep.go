package main

import (
	"os"
	"path/filepath"
	"time"
)

// The user asked for Spotify to go through the proxy. Reinstalling Spotify wipes that setting, so remember the wish.
func wishPath() string { return filepath.Join(dataDir(), "connected") }

func setWish(on bool) {
	if on {
		os.WriteFile(wishPath(), nil, 0o600)
	} else {
		os.Remove(wishPath())
	}
}

// keep puts the setting back after Spotify was reinstalled or reset.
func (a *App) keep() {
	if applied(spotifyInstalls()) {
		setWish(true)
	}
	var last time.Time
	for ; ; time.Sleep(10 * time.Second) {
		in := spotifyInstalls()
		if !fileExists(wishPath()) || len(in) == 0 || applied(in) || a.upstream().Addr == "" {
			continue
		}
		run := spotifyRunning()
		if run && time.Since(last) < 10*time.Minute {
			continue // do not fight with the user or with an installer
		}
		last = time.Now()
		a.spot.Lock()
		if run {
			stopSpotify()
		}
		err := setSpotify(true)
		if run {
			startSpotify()
		}
		a.spot.Unlock()
		if err != nil {
			a.log("reconnect Spotify: " + err.Error())
		} else {
			a.log("Spotify had lost the proxy setting, connected again")
		}
		a.changed()
	}
}
