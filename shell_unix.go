//go:build !windows

package main

func integrate(exe string, on bool)       {}
func waitTaskbar()                        {}
func offerHandler() error                 { return nil }
func supervise(args []string) (int, bool) { return 0, false }

func closeWindows() {}
