//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

func removeProgram(exe string) {
	os.Remove(exe)
	os.Remove(filepath.Dir(exe))
}
