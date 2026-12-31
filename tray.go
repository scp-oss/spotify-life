package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"
	"time"

	"fyne.io/systray"
)

var levelColor = map[string]color.RGBA{
	"ok":   {0x1e, 0xd7, 0x60, 255},
	"warn": {0xff, 0xb0, 0x3a, 255},
	"bad":  {0xf1, 0x5e, 0x6c, 255},
	"idle": {0xa7, 0xa7, 0xa7, 255},
}

// The pulse line on the icon, in units of its width. When the proxy is down the line goes flat.
var pulse = [][2]float64{{.14, .52}, {.32, .52}, {.41, .27}, {.55, .76}, {.65, .52}, {.86, .52}}

func drawIcon(level string, n int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, n, n))
	c, line := levelColor[level], pulse
	if level == "bad" || level == "idle" {
		line = [][2]float64{{.2, .5}, {.8, .5}}
	}
	const ss = 4
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var disc, ink int
			for k := 0; k < ss*ss; k++ {
				px := (float64(x) + (float64(k%ss)+.5)/ss) / float64(n)
				py := (float64(y) + (float64(k/ss)+.5)/ss) / float64(n)
				if math.Hypot(px-.5, py-.5) > .49 {
					continue
				}
				disc++
				for i := 0; i+1 < len(line); i++ {
					if segDist(px, py, line[i], line[i+1]) < .055 {
						ink++
						break
					}
				}
			}
			if disc == 0 {
				continue
			}
			mix := func(v uint8) uint8 { return uint8((int(v)*(disc-ink) + 0x12*ink) / disc) }
			a := uint8(255 * disc / (ss * ss))
			im.Set(x, y, color.NRGBA{mix(c.R), mix(c.G), mix(c.B), a})
		}
	}
	return im
}

func segDist(x, y float64, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	t := math.Max(0, math.Min(1, ((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-a[0]-t*dx, y-a[1]-t*dy)
}

func iconBytes(level string) []byte {
	if osName == "windows" {
		return ico(drawIcon(level, 32))
	}
	var b bytes.Buffer
	png.Encode(&b, drawIcon(level, 44))
	return b.Bytes()
}

// ico packs the picture the way Windows expects it: 32-bit rows from the bottom up, then an empty mask.
func ico(im *image.RGBA) []byte {
	n := im.Bounds().Dx()
	mask := (n + 31) / 32 * 4 * n
	var b bytes.Buffer
	w := func(v ...any) {
		for _, x := range v {
			binary.Write(&b, binary.LittleEndian, x)
		}
	}
	w(uint16(0), uint16(1), uint16(1), uint8(n), uint8(n), uint16(0), uint16(1), uint16(32), uint32(40+n*n*4+mask), uint32(22))
	w(uint32(40), int32(n), int32(2*n), uint16(1), uint16(32), uint32(0), uint32(n*n*4+mask), [4]uint32{})
	for y := n - 1; y >= 0; y-- {
		for x := 0; x < n; x++ {
			c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, mask))
	return b.Bytes()
}

func statusLine(s State, ru bool) string {
	pick := func(r, e string) string {
		if ru {
			return r
		}
		return e
	}
	cc := strings.ToUpper(s.Check.Country)
	switch {
	case s.Proxy == "":
		return pick("Прокси не задан", "No proxy set")
	case s.Check.At.IsZero():
		return pick("Проверяю прокси…", "Checking the proxy…")
	case s.Check.Err == "auth":
		return pick("Прокси не принял логин или пароль", "The proxy refused the login or password")
	case s.Check.Err == "blocked":
		return pick("Spotify не работает в стране прокси", "Spotify is not available in the proxy's country")
	case !s.Check.OK:
		return pick("Прокси не отвечает", "The proxy does not answer")
	case !s.Spotify:
		return pick("Прокси работает: ", "Proxy works: ") + cc + pick(". Spotify не найден", ". Spotify not found")
	case !s.Applied:
		return pick("Прокси работает: ", "Proxy works: ") + cc + pick(". Spotify не подключён", ". Spotify is not connected to it")
	case s.Strict && s.Stale:
		return "Spotify: " + cc + pick(". Обнови пункт 2 в настройках", ". Update step 2 in the settings")
	case !s.Strict || s.SniErr != "":
		return "Spotify: " + cc + pick(". Вход идёт мимо прокси", ". Login bypasses the proxy")
	}
	return "Spotify: " + cc + pick(". Всё через прокси", ". Everything goes through the proxy")
}

// runTray blocks until the user chooses Quit.
func runTray(a *App) {
	ru := russian()
	t := func(r, e string) string {
		if ru {
			return r
		}
		return e
	}
	waitTaskbar()
	ready, off := make(chan struct{}), false
	if osName == "windows" {
		go func() {
			select {
			case <-ready:
			case <-time.After(20 * time.Second):
				a.log("the tray icon did not appear, starting again")
				os.Exit(3)
			}
		}()
	}
	systray.Run(func() {
		close(ready)
		systray.SetIcon(iconBytes("idle"))
		systray.SetTooltip("Spotify Life")
		st := systray.AddMenuItem(statusLine(a.state(), ru), "")
		st.Disable()
		systray.AddSeparator()
		open := systray.AddMenuItem(t("Настройки…", "Settings…"), "")
		web := systray.AddMenuItem(t("Браузер Spotify", "Spotify browser"), "")
		check := systray.AddMenuItem(t("Проверить прокси", "Check the proxy"), "")
		again := systray.AddMenuItem(t("Перезапустить Spotify", "Restart Spotify"), "")
		systray.AddSeparator()
		quit := systray.AddMenuItem(t("Выключить (Spotify останется без сети)", "Quit (Spotify will have no network)"), "")

		paint := make(chan struct{}, 1)
		a.mu.Lock()
		a.change = func() {
			select {
			case paint <- struct{}{}:
			default:
			}
		}
		a.mu.Unlock()
		paint <- struct{}{}
		go func() {
			level, text := "", ""
			tick := time.NewTicker(20 * time.Second) // notices a changed hosts file or Spotify setting
			for {
				select {
				case <-paint:
				case <-tick.C:
				}
				s := a.state()
				if s.Level != level {
					level = s.Level
					systray.SetIcon(iconBytes(level))
				}
				if n := statusLine(s, ru); n != text {
					text = n
					st.SetTitle(text)
					systray.SetTooltip("Spotify Life\n" + text)
				}
			}
		}()
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					go openURL(a.uiURL())
				case <-web.ClickedCh:
					go func() {
						if err := openBrowser(startPage); err != nil { // no browser yet: the settings page offers to download one
							a.log("Spotify browser: " + err.Error())
							openURL(a.uiURL())
						}
					}()
				case <-check.ClickedCh:
					go a.check()
				case <-again.ClickedCh:
					go func() { stopSpotify(); startSpotify() }()
				case <-quit.ClickedCh:
					a.log("switched off from the menu")
					off = true
					systray.Quit()
				}
			}
		}()
	}, func() {})
	if osName == "windows" && !off {
		a.log("the tray icon closed by itself")
		os.Exit(3)
	}
}
