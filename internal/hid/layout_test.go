package hid

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tfyl/jkvm/internal/kvm/kvmtest"
)

func builtin(t *testing.T) *Layouts {
	t.Helper()
	s, err := BuiltinLayouts()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// table returns the built-in table for the layout name.
func table(t *testing.T, name string) *layout {
	t.Helper()
	l, err := builtin(t).layout(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func charOf(t *testing.T, name string, r rune) charKeys {
	t.Helper()
	c, ok := table(t, name).chars[r]
	if !ok {
		t.Fatalf("%s has no %q", name, r)
	}
	return c
}

func layoutFunc(t *testing.T, name string) func() (*layout, error) {
	return func() (*layout, error) { return table(t, name), nil }
}

func TestBuiltinLayouts(t *testing.T) {
	s := builtin(t)
	if s.Source != SourceBuiltin || !strings.HasPrefix(s.Firmware, "release/") || len(s.Commit) != 40 {
		t.Errorf("source %q firmware %q commit %q; keyboard-layouts.source is %q", s.Source, s.Firmware, s.Commit, builtinSource)
	}
	for _, code := range []string{"en-US", "en-UK", "da-DK", "de-DE", "fr-FR", "ja-JP", "ru-RU"} {
		if !slices.Contains(s.Codes(), code) {
			t.Errorf("built-in layouts lack %s: %v", code, s.Codes())
		}
	}
}

// Every key the snapshot names must have a HID usage, or its characters
// would silently be untypable.
func TestSnapshotKeyNamesMapToCodes(t *testing.T) {
	var doc map[string]map[string]keyCombo
	if err := json.Unmarshal(builtinJSON, &doc); err != nil {
		t.Fatal(err)
	}
	for code, entries := range doc {
		for char, c := range entries {
			infos := []keyInfo{c.keyInfo}
			if c.AccentKey != nil {
				infos = append(infos, *c.AccentKey)
			}
			for _, k := range infos {
				if _, ok := keyCodes[k.Key]; !ok {
					t.Errorf("%s %q: no HID usage for key %q", code, char, k.Key)
				}
			}
		}
	}
}

// TestParity checks the firmware's en-US and en-UK tables against jkvm's
// hand-written tables they replaced (testdata/strokes-*.txt): every
// character the old tables typed must be typed the same way.
func TestParity(t *testing.T) {
	for _, name := range []string{"en-US", "en-UK"} {
		f, err := os.Open(filepath.Join("testdata", "strokes-"+name+".txt"))
		if err != nil {
			t.Fatal(err)
		}
		l := table(t, name)
		sc := bufio.NewScanner(f)
		n := 0
		for sc.Scan() {
			line := sc.Text()
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			q, err := strconv.QuotedPrefix(line)
			if err != nil {
				t.Fatalf("%s: %q: %v", name, line, err)
			}
			r, _, _, _ := strconv.UnquoteChar(q[1:len(q)-1], '\'')
			fields := strings.Fields(line[len(q):])
			key, _ := strconv.ParseUint(fields[0], 16, 8)
			mod, _ := strconv.ParseUint(fields[1], 16, 8)
			want := charKeys{stroke: stroke{byte(key), byte(mod)}, dead: len(fields) > 2 && fields[2] == "dead"}
			got, ok := l.chars[r]
			if !ok || got.stroke != want.stroke || got.dead != want.dead || got.accent != nil {
				t.Errorf("%s %q: firmware table gives %+v (present %v), jkvm's old table %+v", name, r, got, ok, want)
			}
			n++
		}
		_ = f.Close()
		if err := sc.Err(); err != nil || n < 90 {
			t.Errorf("%s: read %d characters, %v", name, n, err)
		}
	}
}

func TestTextStepsDeadKey(t *testing.T) {
	steps, err := table(t, "da-DK").textSteps("~a", 30)
	if err != nil {
		t.Fatal(err)
	}
	want := []macroStep{
		{mod: ModAltGr, keys: []byte{0x30}, delay: 20}, {delay: 30}, // ~ (AltGr+BracketRight, dead)
		{keys: []byte{0x2c}, delay: 20}, {delay: 30}, // Space
		{keys: []byte{0x04}, delay: 20}, {delay: 30}, // a
	}
	if !stepsEqual(steps, want) {
		t.Errorf("got %v\nwant %v", steps, want)
	}
}

func TestTextStepsAccent(t *testing.T) {
	want := []macroStep{
		{keys: []byte{0x2e}, delay: 20}, {delay: 20}, // ´ (Equal, the acute dead key)
		{keys: []byte{0x08}, delay: 20}, {delay: 20}, // e
	}
	// Precomposed and decomposed é both type as ´ then e.
	for _, text := range []string{"é", "é"} {
		steps, err := table(t, "da-DK").textSteps(text, 20)
		if err != nil {
			t.Fatal(err)
		}
		if !stepsEqual(steps, want) {
			t.Errorf("%q: got %v\nwant %v", text, steps, want)
		}
	}
}

func stepsEqual(a, b []macroStep) bool {
	return slices.EqualFunc(a, b, func(x, y macroStep) bool {
		return x.mod == y.mod && x.delay == y.delay && slices.Equal(x.keys, y.keys)
	})
}

func TestTextStepsUntypable(t *testing.T) {
	_, err := table(t, "en-US").textSteps("a£b€£", 20)
	ue, ok := errors.AsType[*UntypableError](err)
	if !ok {
		t.Fatalf("err = %v, want *UntypableError", err)
	}
	if ue.Layout != "en-US" || !slices.Equal(ue.Chars, []string{"'£'", "'€'"}) {
		t.Errorf("got %+v", ue)
	}
}

func TestTextStepsWhitespaceOnEveryLayout(t *testing.T) {
	s := builtin(t)
	for _, code := range s.Codes() {
		if _, err := s.byCode[code].textSteps("a\tb c\r\nd", 20); err != nil && !strings.Contains(err.Error(), "'a'") {
			t.Errorf("%s: %v", code, err)
		}
	}
}

func TestLookup(t *testing.T) {
	s := builtin(t)
	for in, want := range map[string]string{
		"en-US": "en-US", "us": "en-US", "EN_us": "en-US", "en": "en-US",
		"en-UK": "en-UK", "en-GB": "en-UK", "en_GB": "en-UK", "uk": "en-UK", "gb": "en-UK",
		"da-DK": "da-DK", "da_dk": "da-DK", "da": "da-DK", "dk": "da-DK",
		"de": "de-DE", "DE-de": "de-DE", "de-CH": "de-CH", "fr": "fr-FR", "fr_CA": "fr-CA",
		"es": "es-ES", "it": "it-IT", "sv": "sv-SE", "se": "sv-SE", "nb": "nb-NO", "no": "nb-NO",
		"pl": "pl-PL", "pt": "pt-PT", "cs": "cs-CZ", "cz": "cs-CZ", "hu": "hu-HU",
		"sl": "sl-SI", "si": "sl-SI", "ru": "ru-RU", "ja": "ja-JP", "jp": "ja-JP",
		"be": "nl-BE", "fr-BE": "nl-BE", "nl-be": "nl-BE",
	} {
		if got, err := s.Lookup(in); err != nil || got != want {
			t.Errorf("Lookup(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "xx-XX", "ch", "ca", "en-AU"} {
		_, err := s.Lookup(bad)
		if err == nil || !strings.Contains(err.Error(), "supported: cs-CZ, da-DK,") {
			t.Errorf("Lookup(%q): err = %v, want the supported list", bad, err)
		}
	}
	if got := s.Aliases("en-UK"); !slices.Equal(got, []string{"en-gb", "gb", "uk"}) {
		t.Errorf("Aliases(en-UK) = %v", got)
	}
	// An alias only counts when its layout is in the set.
	small := &Layouts{byCode: map[string]*layout{"de-CH": {code: "de-CH"}}}
	if _, err := small.Lookup("de"); err == nil {
		t.Error("de resolved without de-DE in the set")
	}
}

// layoutsDevice is a fake device that serves the firmware's
// /static/keyboard-layouts.json like newer firmware.
type layoutsDevice struct {
	*kvmtest.Device
	data    string
	ok      bool
	err     error
	fetches int
}

func (d *layoutsDevice) KeyboardLayoutsJSON(context.Context) ([]byte, bool, error) {
	d.fetches++
	return []byte(d.data), d.ok, d.err
}

// deviceTables has one layout that types "a" with the B key, so a test can
// tell whether the device's tables were used.
const deviceTables = `{"xx-XX": {"a": {"key": "KeyB"}, "b": {"key": "NoSuchKey"}}, "en-US": {"a": {"key": "KeyQ"}}}`

func TestLoadLayoutsSource(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		dev    *layoutsDevice
		source string
		reason string
	}{
		{"device", &layoutsDevice{data: deviceTables, ok: true}, SourceDevice, ""},
		{"not served", &layoutsDevice{ok: false}, SourceBuiltin, "doesn't serve"},
		{"request failed", &layoutsDevice{err: errors.New("connection refused")}, SourceBuiltin, "connection refused"},
		{"not JSON", &layoutsDevice{data: "<html>", ok: true}, SourceBuiltin, "unusable"},
		{"wrong shape", &layoutsDevice{data: `{"en-US": [1]}`, ok: true}, SourceBuiltin, "unusable"},
		{"empty", &layoutsDevice{data: `{}`, ok: true}, SourceBuiltin, "no layouts"},
	} {
		c.dev.Device = kvmtest.New(nil)
		s, err := LoadLayouts(ctx, c.dev)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if s.Source != c.source || !strings.Contains(s.Reason, c.reason) || (c.reason == "") != (s.Reason == "") {
			t.Errorf("%s: source %q reason %q; want %q, %q", c.name, s.Source, s.Reason, c.source, c.reason)
		}
		if (s.Source == SourceBuiltin) != (s.Firmware != "") {
			t.Errorf("%s: firmware %q for source %s", c.name, s.Firmware, s.Source)
		}
	}
	// A device without the method (firmware support or not) gets the
	// built-in tables.
	s, err := LoadLayouts(ctx, kvmtest.New(nil))
	if err != nil || s.Source != SourceBuiltin || s.Reason == "" {
		t.Errorf("plain device: %+v, %v", s, err)
	}
	if b := builtin(t); b.Reason != "" {
		t.Errorf("LoadLayouts changed the shared built-in set's Reason to %q", b.Reason)
	}
}

func TestTypeUsesDeviceTables(t *testing.T) {
	d := &layoutsDevice{Device: kvmtest.New(map[string]string{"getKeyboardLayout": `"xx-XX"`}), data: deviceTables, ok: true}
	d.OnHID = ackMacros
	if err := Type(context.Background(), d, "aa", TypeOptions{}); err != nil {
		t.Fatal(err)
	}
	if d.fetches != 1 {
		t.Errorf("fetched the tables %d times, want once", d.fetches)
	}
	if m := d.Sent()[0]; m[7] != 0x05 { // first step's first key: KeyB
		t.Errorf("typed key %#x, want the device table's KeyB (0x05)", m[7])
	}
	// The device's set replaces the built-in one: de-DE isn't in it, and
	// "b" names a key jkvm doesn't know, so it is untypable.
	if err := Type(context.Background(), d, "a", TypeOptions{Layout: "de"}); err == nil || !strings.Contains(err.Error(), "supported: en-US, xx-XX") {
		t.Errorf("de: err = %v", err)
	}
	if err := Type(context.Background(), d, "ab", TypeOptions{Layout: "xx-xx"}); err == nil || !strings.Contains(err.Error(), "cannot type 'b'") {
		t.Errorf("b: err = %v", err)
	}
}

func TestTypeFallsBackToBuiltin(t *testing.T) {
	d := &layoutsDevice{Device: kvmtest.New(map[string]string{"getKeyboardLayout": `"de-DE"`}), ok: false}
	d.OnHID = ackMacros
	if err := Type(context.Background(), d, "z", TypeOptions{}); err != nil {
		t.Fatal(err)
	}
	if m := d.Sent()[0]; m[7] != 0x1c { // de-DE z is the Y key
		t.Errorf("typed key %#x, want de-DE's z (0x1c)", m[7])
	}
}

func TestKeysFetchesOnce(t *testing.T) {
	d := &layoutsDevice{Device: kvmtest.New(nil), data: deviceTables, ok: true}
	d.OnHID = ackMacros
	if err := Keys(context.Background(), d, []string{"ctrl+a", "a", "enter"}, "xx-XX", 0); err != nil {
		t.Fatal(err)
	}
	if d.fetches != 1 {
		t.Errorf("fetched the tables %d times, want once", d.fetches)
	}
	// win+x needs a layout, so with none given Keys asks the device, which
	// doesn't answer getKeyboardLayout here.
	if err := Keys(context.Background(), d, []string{"enter", "win+x"}, "", 0); err == nil {
		t.Error("want an error: getKeyboardLayout is not answered")
	}
	d.fetches = 0
	if err := Keys(context.Background(), d, []string{"enter", "ctrl+alt+Delete"}, "", 0); err != nil || d.fetches != 0 {
		t.Errorf("named keys only: err %v, %d fetches; want none", err, d.fetches)
	}
}
