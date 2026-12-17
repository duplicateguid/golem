package main

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// What is drawn, checked by the escape sequences it holds, over every screen.

var sgrPattern = regexp.MustCompile("\x1b\\[([0-9;:]*)m")

// colourCodes are the colours a frame sets: "rgb", "256:n" or "16:n".
func colourCodes(frame string) []string {
	var codes []string
	for _, match := range sgrPattern.FindAllStringSubmatch(frame, -1) {
		params := strings.FieldsFunc(match[1], func(r rune) bool { return r == ';' || r == ':' })
		for i := 0; i < len(params); i++ {
			n, _ := strconv.Atoi(params[i])
			switch {
			case (n == 38 || n == 48 || n == 58) && i+2 < len(params) && params[i+1] == "5":
				codes = append(codes, "256:"+params[i+2])
				i += 2
			case n == 38 || n == 48 || n == 58:
				codes = append(codes, "rgb")
				i += 4
			case n >= 30 && n <= 37, n >= 40 && n <= 47:
				codes = append(codes, "16:"+strconv.Itoa(n%10))
			case n >= 90 && n <= 97, n >= 100 && n <= 107:
				codes = append(codes, "16:"+strconv.Itoa(n%10+8))
			}
		}
	}
	return codes
}

// screens are frames of every part of the screen, in th.
func screens(t *testing.T, th theme) map[string]string {
	t.Helper()
	const width, height = 100, 30
	frames := map[string]string{}
	shown := func(name string, m model) {
		m.theme = th
		frames[name] = m.render()
		// The note of a terminal that is too small is not a frame.
		if !m.layout().tooSmall {
			checkFrame(t, frames[name], m.width, m.height)
		}
	}
	base := func(keys ...string) model {
		m := fixtureModel(t, width, height)
		m.theme = th
		m, _ = press(t, m, keys...)
		return m
	}
	for _, tab := range []string{"1", "2", "3", "4"} {
		shown("tab "+tab, base(tab))
	}
	shown("help", base("?"))
	shown("filter and mark", base("space", "/", "c"))
	shown("preview", request(t, base(), "u"))

	acting := base()
	acting.activity["cluster"] = rowActivity{Action: verbUpdate}
	acting.activity["report"] = rowActivity{Failed: true}
	acting.status = statusLine{"failed", Danger}
	acting.drawer = true
	acting.logs = []logEntry{{command: "plugin update cluster", stderr: []string{"a line"}}}
	shown("running with the log", acting)

	failed := base()
	failed.err = errors.New("no list")
	shown("fatal", failed)

	shown("consent", consentModel(t, width, height, sampleConsent()))
	shown("narrow", fixtureModel(t, 70, 24))
	shown("small", fixtureModel(t, 40, 10))
	return frames
}

// paletteCodes are the codes a depth may use: the explicit index of each role
// and the two pill texts.
func paletteCodes(profile colorprofile.Profile, dark bool) []string {
	prefix, pillText := "256:", []int{16, 231}
	if profile == colorprofile.ANSI {
		prefix, pillText = "16:", []int{0, 15}
	}
	var codes []string
	for _, v := range Roles {
		index := v.Light256
		switch {
		case profile == colorprofile.ANSI && dark:
			index = v.Dark16
		case profile == colorprofile.ANSI:
			index = v.Light16
		case dark:
			index = v.Dark256
		}
		codes = append(codes, prefix+strconv.Itoa(int(index)))
	}
	for _, index := range pillText {
		codes = append(codes, prefix+strconv.Itoa(index))
	}
	return codes
}

func TestRenderedColourDepths(t *testing.T) {
	tests := []struct {
		name    string
		profile colorprofile.Profile
		dark    bool
	}{
		{"256 dark", colorprofile.ANSI256, true},
		{"256 light", colorprofile.ANSI256, false},
		{"16 dark", colorprofile.ANSI, true},
		{"16 light", colorprofile.ANSI, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			allowed := paletteCodes(tc.profile, tc.dark)
			for name, frame := range screens(t, theme{profile: tc.profile, dark: tc.dark}) {
				codes := colourCodes(frame)
				if len(codes) == 0 {
					t.Errorf("%s: no colour", name)
				}
				for _, code := range codes {
					if !slices.Contains(allowed, code) {
						t.Errorf("%s: colour %s is not one of the depth's", name, code)
						break
					}
				}
			}
		})
	}
}

// NO_COLOR, whatever its value and whatever the terminal reports, leaves no
// colour: symbols, words and brackets only.
func TestRenderedNoColor(t *testing.T) {
	for _, value := range []string{"", "1"} {
		m := fixtureModel(t, 100, 30)
		m.theme = newTheme(func(k string) (string, bool) {
			switch k {
			case "NO_COLOR":
				return value, true
			case "LANG":
				return "en_GB.UTF-8", true
			}
			return "", false
		})
		for _, msg := range []tea.Msg{
			tea.ColorProfileMsg{Profile: colorprofile.TrueColor}, tea.BackgroundColorMsg{},
		} {
			m, _ = send(m, msg)
		}
		for name, frame := range screens(t, m.theme) {
			if codes := colourCodes(frame); len(codes) != 0 {
				t.Errorf("NO_COLOR=%q %s: colours %v", value, name, codes)
			}
		}
		frames := screens(t, m.theme)
		checkContains(t, plain(frames["tab 1"]), "▌ ● cluster", "[required]", "[broken]")
		checkContains(t, plain(frames["running with the log"]), "[failed]")
	}
}

// The reading of the codes themselves, so that the checks above can fail.
func TestColourCodes(t *testing.T) {
	got := colourCodes("\x1b[1;38;2;1;2;3m\x1b[48;5;237m\x1b[30;105m\x1b[7;1mx\x1b[m")
	if want := []string{"rgb", "256:237", "16:0", "16:13"}; !slices.Equal(got, want) {
		t.Errorf("codes = %v, want %v", got, want)
	}
}
