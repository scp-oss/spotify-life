//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

func exeName() string                    { return "spotify-life" }
func hostsPath() string                  { return "/etc/hosts" }
func protect(s string) (string, error)   { return s, nil } // the file itself is readable by the owner only
func unprotect(s string) (string, error) { return s, nil }
func attachConsole()                     {}

func quiet(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).CombinedOutput()
	return string(b), err
}

func launch(a ...string) error {
	c := exec.Command(a[0], a[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func home(p string) string { h, _ := os.UserHomeDir(); return h + "/" + p }
