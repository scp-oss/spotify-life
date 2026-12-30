package main

import (
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const osName = "windows"

var sniAddrs = [][2]string{{"tcp4", "127.0.0.1:443"}, {"tcp6", "[::1]:443"}}

var (
	crypt32   = syscall.NewLazyDLL("crypt32.dll")
	kernel32  = syscall.NewLazyDLL("kernel32.dll")
	shell32   = syscall.NewLazyDLL("shell32.dll")
	runKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName   = "SpotifyLife"
	hideFlags = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
)

func dataDir() string   { return filepath.Join(os.Getenv("LOCALAPPDATA"), "SpotifyLife") }
func exeName() string   { return "spotify-life.exe" }
func hostsPath() string { return filepath.Join(os.Getenv("SystemRoot"), `System32\drivers\etc\hosts`) }

type blob struct {
	n uint32
	p *byte
}

func dpapi(proc string, in []byte) ([]byte, error) {
	if len(in) == 0 {
		return nil, nil
	}
	i, o := blob{uint32(len(in)), &in[0]}, blob{}
	r, _, err := crypt32.NewProc(proc).Call(uintptr(unsafe.Pointer(&i)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&o)))
	if r == 0 {
		return nil, err
	}
	defer kernel32.NewProc("LocalFree").Call(uintptr(unsafe.Pointer(o.p)))
	return append([]byte{}, unsafe.Slice(o.p, o.n)...), nil
}

// The password is stored encrypted for this Windows user (DPAPI).
func protect(s string) (string, error) {
	b, err := dpapi("CryptProtectData", []byte(s))
	return base64.StdEncoding.EncodeToString(b), err
}

func unprotect(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	b, err = dpapi("CryptUnprotectData", b)
	return string(b), err
}

func quiet(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	c.SysProcAttr = hideFlags
	b, err := c.CombinedOutput()
	return string(b), err
}

func launch(a ...string) error {
	c := exec.Command(a[0], a[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // detached, own group
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

func flushDNS() { quiet("ipconfig", "/flushdns") }

func spotifyInstalls() (r []Install) {
	pk, _ := filepath.Glob(filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages", "SpotifyAB.SpotifyMusic_*"))
	for _, p := range pk {
		r = append(r, Install{Prefs: filepath.Join(p, "LocalState", "Spotify", "prefs"),
			Start: []string{"explorer.exe", `shell:AppsFolder\` + filepath.Base(p) + "!Spotify"}})
	}
	exe := filepath.Join(os.Getenv("APPDATA"), "Spotify", "Spotify.exe")
	if _, err := os.Stat(exe); err == nil {
		r = append(r, Install{Prefs: filepath.Join(filepath.Dir(exe), "prefs"), Start: []string{exe}})
	}
	return
}

type proc struct {
	pid, parent uint32
	name        string
}

func processes() (r []proc) {
	s, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(s)
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(s, &e); err == nil; err = syscall.Process32Next(s, &e) {
		r = append(r, proc{e.ProcessID, e.ParentProcessID, syscall.UTF16ToString(e.ExeFile[:])})
	}
	return r
}

func spotifyRunning() bool {
	for _, p := range processes() {
		if strings.EqualFold(p.name, "Spotify.exe") {
			return true
		}
	}
	return false
}
func askSpotifyToQuit() { quiet("taskkill", "/IM", "Spotify.exe") }
func killSpotify()      { quiet("taskkill", "/F", "/T", "/IM", "Spotify.exe") }

func setAutostart(on bool, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		k.DeleteValue(runName)
		return nil
	}
	return k.SetStringValue(runName, `"`+exe+`" run`)
}

func autostartOn() bool { return regString(registry.CURRENT_USER, runKey, runName) != "" }

func regString(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(name)
	return v
}

func startDaemon(exe string) error { return launch(exe, "run") }
func restartSelf(a *App)           { a.listenSNI() }

// elevate runs "exe hosts on|off" after the Windows administrator prompt and waits for it.
func elevate(exe, arg string) error {
	type info struct {
		size                    uint32
		mask                    uint32
		hwnd                    uintptr
		verb, file, params, dir *uint16
		show                    int32
		inst, idl               uintptr
		class                   *uint16
		key                     uintptr
		hot                     uint32
		icon, proc              uintptr
	}
	p := func(s string) *uint16 { v, _ := syscall.UTF16PtrFromString(s); return v }
	i := info{mask: 0x40, verb: p("runas"), file: p(exe), params: p("hosts " + arg)}
	i.size = uint32(unsafe.Sizeof(i))
	r, _, err := shell32.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&i)))
	if r == 0 {
		return err
	}
	h := syscall.Handle(i.proc)
	defer syscall.CloseHandle(h)
	syscall.WaitForSingleObject(h, 60000)
	var code uint32
	syscall.GetExitCodeProcess(h, &code)
	if code != 0 {
		return errors.New("hosts_failed")
	}
	return nil
}

func afterHosts(bool) error { return nil }

func findChromium() []string {
	// The default browser first, if it is a Chromium one.
	if id := regString(registry.CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`, "ProgId"); id != "" {
		if _, c, ok := strings.Cut(regString(registry.CLASSES_ROOT, id+`\shell\open\command`, ""), `"`); ok {
			exe, _, _ := strings.Cut(c, `"`)
			switch strings.ToLower(filepath.Base(exe)) {
			case "chrome.exe", "msedge.exe", "brave.exe", "vivaldi.exe", "browser.exe":
				if fileExists(exe) {
					return []string{exe}
				}
			}
		}
	}
	for _, b := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		for _, p := range []string{`Google\Chrome\Application\chrome.exe`, `Google\Chrome Dev\Application\chrome.exe`,
			`Microsoft\Edge\Application\msedge.exe`, `BraveSoftware\Brave-Browser\Application\brave.exe`, `Vivaldi\Application\vivaldi.exe`} {
			if f := filepath.Join(os.Getenv(b), p); fileExists(f) {
				return []string{f}
			}
		}
	}
	return nil
}

func russian() bool {
	r, _, _ := kernel32.NewProc("GetUserDefaultUILanguage").Call()
	return r&0x3ff == 0x19
}

// attachConsole shows command output when the program was started from a terminal: it is built without its own console.
func attachConsole() {
	if h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE); err == nil && h != 0 {
		return // output is redirected
	}
	if r, _, _ := kernel32.NewProc("AttachConsole").Call(uintptr(0xffffffff)); r != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			os.Stdout, os.Stderr = f, f
		}
	}
}

func launchHidden(name, a, line string) {
	c := exec.Command(name)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000, CmdLine: name + " " + a + ` "` + line + `"`}
	c.Start()
}
