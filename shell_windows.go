package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

var (
	ole32  = syscall.NewLazyDLL("ole32.dll")
	user32 = syscall.NewLazyDLL("user32.dll")
	shlw   = syscall.NewLazyDLL("shlwapi.dll")

	clsidShellLink = syscall.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLink   = syscall.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = syscall.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	folderDesktop  = syscall.GUID{Data1: 0xB4BFCC3A, Data2: 0xDB2C, Data3: 0x424C, Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	folderPrograms = syscall.GUID{Data1: 0xA77F5D77, Data2: 0x2E2B, Data3: 0x44C3, Data4: [8]byte{0xA6, 0xA2, 0xAB, 0xA6, 0x01, 0x05, 0x4A, 0x51}}
	uninstallKey   = `Software\Microsoft\Windows\CurrentVersion\Uninstall\SpotifyLife`
	errNoFolder    = errors.New("no such folder")
)

var texts struct { // strings handed to Windows stay referenced: a bare address does not keep them alive
	sync.Mutex
	m map[string]*uint16
}

func w(s string) uintptr {
	texts.Lock()
	defer texts.Unlock()
	if texts.m == nil {
		texts.m = map[string]*uint16{}
	}
	if texts.m[s] == nil {
		texts.m[s], _ = syscall.UTF16PtrFromString(s)
	}
	return uintptr(unsafe.Pointer(texts.m[s]))
}

func knownFolder(id syscall.GUID) (string, error) {
	var p *uint16
	r, _, _ := shell32.NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(&id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return "", errNoFolder
	}
	defer ole32.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(p)))
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	return string(utf16.Decode(unsafe.Slice(p, n))), nil
}

// com calls method n of a COM object.
func com(obj unsafe.Pointer, n int, args ...uintptr) error {
	vt := *(*unsafe.Pointer)(obj)
	f := *(*uintptr)(unsafe.Add(vt, uintptr(n)*unsafe.Sizeof(uintptr(0))))
	if r, _, _ := syscall.SyscallN(f, append([]uintptr{uintptr(obj)}, args...)...); int32(r) < 0 {
		return fmt.Errorf("error %#x", uint32(r))
	}
	return nil
}

func shortcut(file, exe, note string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole32.NewProc("CoInitializeEx").Call(0, 2)
	var link, pf unsafe.Pointer
	if r, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLink)), uintptr(unsafe.Pointer(&link))); r != 0 {
		return fmt.Errorf("error %#x", uint32(r))
	}
	defer com(link, 2)
	for _, c := range []struct {
		n int
		a []uintptr
	}{{20, []uintptr{w(exe)}}, {9, []uintptr{w(filepath.Dir(exe))}}, {7, []uintptr{w(note)}}, {17, []uintptr{w(exe), 0}}} {
		if err := com(link, c.n, c.a...); err != nil {
			return err
		}
	}
	if err := com(link, 0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&pf))); err != nil {
		return err
	}
	defer com(pf, 2)
	return com(pf, 6, w(file), 1)
}

// integrate adds the program to the Start menu, the desktop and the list of installed apps, or removes it from there.
func integrate(exe string, on bool) {
	first := !fileExists(filepath.Join(dataDir(), "shortcuts"))
	for i, id := range []syscall.GUID{folderPrograms, folderDesktop} {
		d, err := knownFolder(id)
		if err != nil {
			continue
		}
		f := filepath.Join(d, "Spotify Life.lnk")
		switch {
		case !on:
			os.Remove(f)
		case i == 0 || first: // a desktop icon the user deleted does not come back
			note := "Proxy for the Spotify app only"
			if russian() {
				note = "Прокси только для Spotify"
			}
			shortcut(f, exe, note)
		}
	}
	if !on {
		os.Remove(filepath.Join(dataDir(), "shortcuts"))
		registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
		removeHandler()
		return
	}
	os.WriteFile(filepath.Join(dataDir(), "shortcuts"), nil, 0o600)
	size := uint32(9000)
	if st, err := os.Stat(exe); err == nil {
		size = uint32(st.Size() / 1024)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	for n, v := range map[string]string{"DisplayName": "Spotify Life", "DisplayVersion": version, "Publisher": "scp-oss", "DisplayIcon": exe,
		"InstallLocation": filepath.Dir(exe), "URLInfoAbout": "https://github.com/scp-oss/spotify-life", "UninstallString": `"` + exe + `" uninstall`} {
		k.SetStringValue(n, v)
	}
	k.SetDWordValue("EstimatedSize", size)
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
}

const (
	handlerID   = "SpotifyLifeURL"
	classesKey  = `Software\Classes\`
	capsKey     = `Software\SpotifyLife\Capabilities`
	registerKey = `Software\RegisteredApplications`
)

// offerHandler lets Windows open links with the downloaded browser, and only when the computer has no browser at all.
// It does not touch the default browser choice: a browser installed later takes over as usual.
func offerHandler() error {
	if hasBrowser() {
		return nil
	}
	set := func(path string, v ...string) error {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		for i := 0; i+1 < len(v); i += 2 {
			if err := k.SetStringValue(v[i], v[i+1]); err != nil {
				return err
			}
		}
		return nil
	}
	return errors.Join(
		set(classesKey+handlerID, "", "Spotify Life", "URL Protocol", ""),
		set(classesKey+handlerID+`\shell\open\command`, "", `"`+installed()+`" open "%1"`),
		set(capsKey, "ApplicationName", "Spotify Life", "ApplicationDescription", "Spotify Life"),
		set(capsKey+`\URLAssociations`, "http", handlerID, "https", handlerID),
		set(registerKey, "SpotifyLife", capsKey))
}

func removeHandler() {
	for _, p := range []string{classesKey + handlerID + `\shell\open\command`, classesKey + handlerID + `\shell\open`, classesKey + handlerID + `\shell`, classesKey + handlerID,
		capsKey + `\URLAssociations`, capsKey, `Software\SpotifyLife`} {
		registry.DeleteKey(registry.CURRENT_USER, p)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, registerKey, registry.SET_VALUE); err == nil {
		k.DeleteValue("SpotifyLife")
		k.Close()
	}
}

// hasBrowser: is there any program that opens web pages?
func hasBrowser() bool {
	b := make([]uint16, 1024)
	n := uint32(len(b))
	r, _, _ := shlw.NewProc("AssocQueryStringW").Call(0, 2, w("https"), w("open"), uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)))
	return r == 0 && fileExists(syscall.UTF16ToString(b))
}

func ask(text string, flags uintptr) int {
	r, _, _ := user32.NewProc("MessageBoxW").Call(0, w(text), w("Spotify Life"), flags|0x40000)
	return int(r)
}

func openURL(u string) {
	if hasBrowser() {
		quiet("rundll32", "url.dll,FileProtocolHandler", u)
		return
	}
	pick := func(r, e string) string {
		if russian() {
			return r
		}
		return e
	}
	if len(chromium()) == 0 {
		if ask(pick("На компьютере не найден браузер, а он нужен для настройки и входа.\n\nСкачать Chrome for Testing с сайта Google (около 220 МБ)? Он останется только внутри Spotify Life.",
			"No browser was found, and one is needed for the settings and login.\n\nDownload Chrome for Testing from Google (about 220 MB)? It stays inside Spotify Life only."), 0x24) != 6 {
			return
		}
		if fetchBrowser(func(string) {}) != nil {
			ask(pick("Браузер не скачался. Проверь интернет и открой Spotify Life ещё раз.", "The browser did not download. Check the connection and open Spotify Life again."), 0x30)
			return
		}
	}
	launch(append(chromium(), "--user-data-dir="+filepath.Join(dataDir(), "settings-profile"), "--no-first-run", "--no-default-browser-check", "--window-size=960,900", "--app="+u)...)
}

// waitTaskbar: at sign-in this program can start before the taskbar, and then there is nowhere to put the icon.
func waitTaskbar() {
	for i := 0; i < 240; i++ {
		if r, _, _ := user32.NewProc("FindWindowW").Call(w("Shell_TrayWnd"), 0); r != 0 {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// supervise runs the background part as a child and starts it again if it falls, with the reason in the log.
func supervise(args []string) (int, bool) {
	exe, err := os.Executable()
	if err != nil {
		return 0, false
	}
	a := &App{}
	for fast := 0; ; {
		c := exec.Command(exe, append([]string{"run", "--child"}, args...)...)
		c.SysProcAttr = hideFlags
		crash := filepath.Join(dataDir(), "crash.log")
		if f, err := os.Create(crash); err == nil {
			c.Stderr = f
			defer f.Close()
		}
		start := time.Now()
		err := c.Run()
		if err == nil {
			return 0, true
		}
		b, _ := os.ReadFile(crash)
		if len(b) > 1500 {
			b = b[:1500]
		}
		a.log("the background part stopped: " + err.Error() + " " + string(b))
		if time.Since(start) > time.Minute {
			fast = 0
		} else if fast++; fast == 4 {
			args = []string{"--no-tray"}
		} else if fast > 8 {
			return 1, true
		}
		time.Sleep(3 * time.Second)
	}
}

// closeWindows closes the browser windows this program opened: they are the ones that hold its own profile folders.
func closeWindows() {
	rm := syscall.NewLazyDLL("rstrtmgr.dll")
	for _, n := range []string{"login-profile", "settings-profile"} {
		f := filepath.Join(dataDir(), n, "lockfile")
		if !fileExists(f) {
			continue
		}
		var id uint32
		key := make([]uint16, 33)
		if r, _, _ := rm.NewProc("RmStartSession").Call(uintptr(unsafe.Pointer(&id)), 0, uintptr(unsafe.Pointer(&key[0]))); r != 0 {
			continue
		}
		files := []uintptr{w(f)}
		rm.NewProc("RmRegisterResources").Call(uintptr(id), 1, uintptr(unsafe.Pointer(&files[0])), 0, 0, 0, 0)
		rm.NewProc("RmShutdown").Call(uintptr(id), 1, 0)
		rm.NewProc("RmEndSession").Call(uintptr(id))
		time.Sleep(500 * time.Millisecond)
	}
}
