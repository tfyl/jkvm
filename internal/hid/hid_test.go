package hid

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestLayouts(t *testing.T) {
	cases := []struct {
		layout string
		r      rune
		want   stroke
	}{
		{"en-US", '@', stroke{0x1f, ModShift}},
		{"en-UK", '@', stroke{0x34, ModShift}},
		{"en-US", '"', stroke{0x34, ModShift}},
		{"en-UK", '"', stroke{0x1f, ModShift}},
		{"en-UK", '\\', stroke{0x64, 0}},
		{"en-UK", '£', stroke{0x20, ModShift}},
		{"en-UK", '€', stroke{0x21, ModAltGr}},
		{"en-US", 'Q', stroke{0x14, ModShift}},
		{"en-US", '0', stroke{0x27, 0}},
		{"en-US", '9', stroke{0x26, 0}},
		{"en-US", '2', stroke{0x1f, 0}},
		{"en-US", '\n', stroke{0x28, 0}},
		{"en-US", '\t', stroke{0x2b, 0}},
		// da-DK, checked on a Linux console with the dk keymap (#7).
		{"da-DK", '/', stroke{0x24, ModShift}},
		{"da-DK", '-', stroke{0x38, 0}},
		{"da-DK", '|', stroke{0x2e, ModAltGr}},
		{"da-DK", '\\', stroke{0x64, ModAltGr}},
		{"da-DK", '~', stroke{0x30, ModAltGr}},
		{"da-DK", '@', stroke{0x1f, ModAltGr}},
		{"da-DK", 'æ', stroke{0x33, 0}},
		{"da-DK", 'ø', stroke{0x34, 0}},
		{"da-DK", 'Å', stroke{0x2f, ModShift}},
	}
	for _, c := range cases {
		if got := charOf(t, c.layout, c.r); got.stroke != c.want || got.accent != nil {
			t.Errorf("%s %q = %+v, want %+v", c.layout, c.r, got, c.want)
		}
	}
	for _, c := range []struct {
		layout string
		r      rune
		dead   bool
	}{
		{"da-DK", '~', true}, {"da-DK", '^', true}, {"da-DK", '¨', true}, {"da-DK", '´', true}, {"da-DK", '`', true},
		{"da-DK", '|', false}, {"en-US", '~', false},
	} {
		if got := charOf(t, c.layout, c.r); got.dead != c.dead {
			t.Errorf("%s %q dead = %v, want %v", c.layout, c.r, got.dead, c.dead)
		}
	}
	if _, ok := table(t, "en-US").chars['£']; ok {
		t.Error("US layout should not have £")
	}
}

func TestParseCombo(t *testing.T) {
	cases := []struct {
		layout string
		in     string
		mod    byte
		keys   []byte
	}{
		{"en-US", "win+x", ModMeta, []byte{0x1b}},
		{"en-US", "ctrl+alt+Delete", ModCtrl | ModAlt, []byte{0x4c}},
		{"en-US", "enter", 0, []byte{0x28}},
		{"en-US", "F11", 0, []byte{0x44}},
		{"en-US", "shift", ModShift, nil},
		{"en-US", "ctrl+shift+Esc", ModCtrl | ModShift, []byte{0x29}},
		{"en-US", "ctrl++", ModCtrl | ModShift, []byte{0x2e}},
		{"en-US", "alt+F4", ModAlt, []byte{0x3d}},
		{"en-US", "f13", 0, []byte{0x68}},
		{"en-US", "ctrl+Z", ModCtrl, []byte{0x1d}},
		{"de-DE", "ctrl+z", ModCtrl, []byte{0x1c}}, // QWERTZ
		{"fr-FR", "ctrl+a", ModCtrl, []byte{0x14}}, // AZERTY
		{"da-DK", "ctrl+Æ", ModCtrl, []byte{0x33}}, // a letter means its key
		{"da-DK", "~", ModAltGr, []byte{0x30}},     // dead key: no Space in a combo
		{"da-DK", "ctrl+alt+\\", ModCtrl | ModAltGr | ModAlt, []byte{0x64}},
	}
	for _, c := range cases {
		mod, keys, err := parseCombo(c.in, layoutFunc(t, c.layout))
		if err != nil {
			t.Errorf("%s %s: %v", c.layout, c.in, err)
			continue
		}
		if mod != c.mod || !bytes.Equal(keys, c.keys) {
			t.Errorf("%s %s = %#x %v, want %#x %v", c.layout, c.in, mod, keys, c.mod, c.keys)
		}
	}
	for _, bad := range []string{"", "ctrl+", "foo", "win+nope", "ctrl+£"} {
		if _, _, err := parseCombo(bad, layoutFunc(t, "en-US")); err == nil {
			t.Errorf("%q: want error", bad)
		}
	}
	// é is typed as the acute dead key, then e: not a single key.
	if _, _, err := parseCombo("ctrl+é", layoutFunc(t, "da-DK")); err == nil || !strings.Contains(err.Error(), "dead key") {
		t.Errorf("ctrl+é on da-DK: err = %v, want a dead key error", err)
	}
	// Named keys and modifiers never need the layout.
	noLayout := func() (*layout, error) { t.Error("layout looked up"); return nil, errors.New("no layout") }
	if _, _, err := parseCombo("ctrl+alt+Delete", noLayout); err != nil {
		t.Error(err)
	}
}

func TestEncodeMacro(t *testing.T) {
	got := encodeMacro([]macroStep{{mod: ModShift, keys: []byte{0x04}, delay: 20}, {delay: 300}}, true)
	want := []byte{0x07, 1, 0, 0, 0, 2,
		0x02, 0x04, 0, 0, 0, 0, 0, 0, 20,
		0, 0, 0, 0, 0, 0, 0, 0x01, 0x2c}
	if !bytes.Equal(got, want) {
		t.Errorf("got % x\nwant % x", got, want)
	}
}

func TestToAbs(t *testing.T) {
	x, y, err := toAbs(Point{X: 1919, Y: 0, Width: 1920, Height: 1080})
	if err != nil || x > absMax || x < absMax-20 || y < 1 || y > 20 {
		t.Errorf("got %d %d %v", x, y, err)
	}
	x, y, _ = toAbs(Point{X: 0.5, Y: 1, Normalized: true})
	if x != 16384 || y != absMax {
		t.Errorf("normalised: %d %d", x, y)
	}
	if _, _, err := toAbs(Point{X: 1920, Y: 0, Width: 1920, Height: 1080}); err == nil {
		t.Error("want out-of-range error")
	}
}
