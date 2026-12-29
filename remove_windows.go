package main

import "path/filepath"

// A running program cannot delete its own file on Windows, so a short-lived command does it a moment later.
func removeProgram(exe string) {
	launchHidden("cmd", "/c", "ping -n 3 127.0.0.1 >nul & del /q \""+exe+"\" & rmdir \""+filepath.Dir(exe)+"\"")
}
