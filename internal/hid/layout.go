package hid

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// USB HID modifier bits (firmware ui/src/keyboardMappings.ts `modifiers`).
const (
	ModCtrl       byte = 0x01
	ModShift      byte = 0x02
	ModAlt        byte = 0x04
	ModMeta       byte = 0x08
	ModRightCtrl  byte = 0x10
	ModRightShift byte = 0x20
	ModAltGr      byte = 0x40 // AltRight
	ModRightMeta  byte = 0x80
)

// stroke is one key press: usage code plus modifiers.
type stroke struct {
	key byte
	mod byte
}

// keyInfo and keyCombo are one character's entry in the firmware's
// keyboard-layouts.json (and jkvm's snapshot of it), as written by
// ui/tools/export_keyboard_layouts.mjs in jetkvm/kvm.
type keyInfo struct {
	Key      string `json:"key"`
	Shift    bool   `json:"shift,omitempty"`
	AltRight bool   `json:"altRight,omitempty"`
}

type keyCombo struct {
	keyInfo
	// DeadKey: the key only produces the character when followed by Space.
	DeadKey bool `json:"deadKey,omitempty"`
	// AccentKey is a dead key pressed before Key, e.g. ´ then e for é.
	AccentKey *keyInfo `json:"accentKey,omitempty"`
}

// stroke resolves the key name; ok is false for a name jkvm doesn't know.
func (k keyInfo) stroke() (stroke, bool) {
	code, ok := keyCodes[k.Key]
	if !ok {
		return stroke{}, false
	}
	var mod byte
	if k.Shift {
		mod |= ModShift
	}
	if k.AltRight {
		mod |= ModAltGr
	}
	return stroke{code, mod}, true
}

// charKeys is how a layout types one character: an optional accent (dead)
// key, the key itself, and Space after it if the key is a dead key.
type charKeys struct {
	accent *stroke
	stroke
	dead bool
}

// layout is one layout's table, keyed by character.
type layout struct {
	code  string // the firmware's isoCode, e.g. "da-DK"
	chars map[rune]charKeys
}

// alwaysTypable are typed with the same key on every layout, so text with
// them works even on a table that lacks them (the firmware's have no "\t").
var alwaysTypable = map[rune]string{'\t': "Tab", ' ': "Space", '\n': "Enter"}

// parseLayouts parses a keyboard-layouts.json document. A character whose
// entry names a key jkvm doesn't know is left out, so it is untypable.
func parseLayouts(data []byte) (map[string]*layout, error) {
	var doc map[string]map[string]keyCombo
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc) == 0 {
		return nil, errors.New("no layouts")
	}
	out := make(map[string]*layout, len(doc))
	for code, entries := range doc {
		l := &layout{code: code, chars: make(map[rune]charKeys, len(entries)+len(alwaysTypable))}
		for char, c := range entries {
			// Text is typed one code point at a time, so only single code
			// point entries can ever be looked up.
			r := []rune(norm.NFC.String(char))
			if len(r) != 1 {
				continue
			}
			s, ok := c.stroke()
			if !ok {
				continue
			}
			ck := charKeys{stroke: s, dead: c.DeadKey}
			if c.AccentKey != nil {
				a, ok := c.AccentKey.stroke()
				if !ok {
					continue
				}
				ck.accent = &a
			}
			l.chars[r[0]] = ck
		}
		for r, name := range alwaysTypable {
			if _, ok := l.chars[r]; !ok {
				l.chars[r] = charKeys{stroke: stroke{key: keyCodes[name]}}
			}
		}
		out[code] = l
	}
	return out, nil
}

// Sources of a Layouts set.
const (
	SourceDevice  = "device"   // the connected device's /static/keyboard-layouts.json
	SourceBuiltin = "built-in" // the snapshot built into jkvm
)

// Layouts is a set of keyboard layout tables and where it came from.
type Layouts struct {
	Source string // SourceDevice or SourceBuiltin
	// Firmware and Commit name the jetkvm/kvm release the built-in tables
	// were taken from, e.g. "release/0.5.11". Empty for SourceDevice.
	Firmware, Commit string
	// Reason says why the device's tables were not used. Empty when they
	// were, or when the device was not asked.
	Reason string

	byCode map[string]*layout
}

// Codes returns the layouts' isoCodes, sorted.
func (s *Layouts) Codes() []string {
	codes := make([]string, 0, len(s.byCode))
	for c := range s.byCode {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	return codes
}

// layoutAliases are short names for layouts. Each names one layout; an alias
// whose layout is not in the set is ignored, and an isoCode in the set wins
// over an alias of the same name.
var layoutAliases = map[string]string{
	"us": "en-US", "en": "en-US",
	"uk": "en-UK", "gb": "en-UK", "en-gb": "en-UK",
	"da": "da-DK", "dk": "da-DK",
	"de": "de-DE",
	"fr": "fr-FR",
	"es": "es-ES",
	"it": "it-IT",
	"sv": "sv-SE", "se": "sv-SE",
	"nb": "nb-NO", "no": "nb-NO",
	"pl": "pl-PL",
	"pt": "pt-PT",
	"cs": "cs-CZ", "cz": "cs-CZ",
	"hu": "hu-HU",
	"sl": "sl-SI", "si": "sl-SI",
	"ru": "ru-RU",
	"ja": "ja-JP", "jp": "ja-JP",
	// The firmware's Belgian layout is ui/src/keyboardLayouts/fr_BE.ts with
	// isoCode nl-BE; French and Dutch speakers in Belgium share it.
	"be": "nl-BE", "fr-be": "nl-BE",
}

func foldLayoutName(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", "-"))
}

// Lookup returns the isoCode of the layout called name: an isoCode in the
// set, matched ignoring case and "_" versus "-", or an alias such as "uk",
// "de" or "jp".
func (s *Layouts) Lookup(name string) (string, error) {
	folded := foldLayoutName(name)
	for code := range s.byCode {
		if foldLayoutName(code) == folded {
			return code, nil
		}
	}
	if code, ok := layoutAliases[folded]; ok {
		if _, ok := s.byCode[code]; ok {
			return code, nil
		}
	}
	return "", fmt.Errorf("unsupported keyboard layout %q (supported: %s)", name, strings.Join(s.Codes(), ", "))
}

// Aliases returns the aliases Lookup accepts for the layout code, sorted.
func (s *Layouts) Aliases(code string) []string {
	var out []string
	for alias, c := range layoutAliases {
		if c != code {
			continue
		}
		if got, err := s.Lookup(alias); err == nil && got == code {
			out = append(out, alias)
		}
	}
	slices.Sort(out)
	return out
}

// layout returns the table for name (see Lookup).
func (s *Layouts) layout(name string) (*layout, error) {
	code, err := s.Lookup(name)
	if err != nil {
		return nil, err
	}
	return s.byCode[code], nil
}

// textSteps turns text into macro steps, following the firmware's own
// TextSteps (internal/keyboard/layout.go in jetkvm/kvm): per character the
// accent key if any, then the key, then Space if it is a dead key. Each
// press is held 20ms and followed by a release held delay ms.
func (l *layout) textSteps(text string, delay uint16) ([]macroStep, error) {
	text = norm.NFC.String(strings.ReplaceAll(text, "\r\n", "\n"))
	var (
		steps []macroStep
		bad   []string
		seen  = map[rune]bool{}
	)
	press := func(s stroke) {
		steps = append(steps,
			macroStep{mod: s.mod, keys: []byte{s.key}, delay: 20},
			macroStep{delay: delay})
	}
	for _, r := range text {
		c, ok := l.chars[r]
		if !ok {
			if !seen[r] {
				seen[r] = true
				bad = append(bad, fmt.Sprintf("%q", r))
			}
			continue
		}
		if c.accent != nil {
			press(*c.accent)
		}
		press(c.stroke)
		if c.dead {
			press(stroke{key: keyCodes["Space"]})
		}
	}
	if len(bad) > 0 {
		return nil, &UntypableError{Layout: l.code, Chars: bad}
	}
	return steps, nil
}

// comboKey is the key for character c in a combo. A letter means its key,
// so "ctrl+Z" is ctrl+z. A dead key is pressed alone (no Space), and a
// character that needs an accent key first can't be part of a combo.
func (l *layout) comboKey(c rune) (stroke, error) {
	if lower := unicode.ToLower(c); lower != c {
		if _, ok := l.chars[lower]; ok {
			c = lower
		}
	}
	ck, ok := l.chars[c]
	if !ok {
		return stroke{}, fmt.Errorf("key %q not on layout %s", string(c), l.code)
	}
	if ck.accent != nil {
		return stroke{}, fmt.Errorf("%q on layout %s is typed with a dead key and then another key, so it can't be part of a combo; use jkvm type", string(c), l.code)
	}
	return ck.stroke, nil
}

// namedKeys are layout-independent keys addressable in combos. Names are
// matched case-insensitively.
var namedKeys = map[string]byte{
	"enter": 0x28, "return": 0x28, "esc": 0x29, "escape": 0x29, "backspace": 0x2a,
	"tab": 0x2b, "space": 0x2c, "capslock": 0x39, "printscreen": 0x46, "prtsc": 0x46,
	"scrolllock": 0x47, "pause": 0x48, "insert": 0x49, "ins": 0x49, "home": 0x4a,
	"pageup": 0x4b, "pgup": 0x4b, "delete": 0x4c, "del": 0x4c, "end": 0x4d,
	"pagedown": 0x4e, "pgdn": 0x4e, "right": 0x4f, "left": 0x50, "down": 0x51, "up": 0x52,
	"numlock": 0x53, "menu": 0x65, "contextmenu": 0x65, "application": 0x65,
	"minus": 0x2d, "equal": 0x2e, "comma": 0x36, "period": 0x37, "slash": 0x38,
	"backslash": 0x31, "semicolon": 0x33, "quote": 0x34, "backquote": 0x35,
	"bracketleft": 0x2f, "bracketright": 0x30, "intlbackslash": 0x64,
	"kp0": 0x62, "kp1": 0x59, "kp2": 0x5a, "kp3": 0x5b, "kp4": 0x5c, "kp5": 0x5d,
	"kp6": 0x5e, "kp7": 0x5f, "kp8": 0x60, "kp9": 0x61, "kpenter": 0x58,
	"kpplus": 0x57, "kpminus": 0x56, "kpmultiply": 0x55, "kpdivide": 0x54, "kpdecimal": 0x63,
}

func init() {
	for i := 1; i <= 12; i++ {
		namedKeys[fmt.Sprintf("f%d", i)] = byte(0x3a + i - 1)
	}
	for i := 13; i <= 24; i++ {
		namedKeys[fmt.Sprintf("f%d", i)] = byte(0x68 + i - 13)
	}
}

var modifierNames = map[string]byte{
	"ctrl": ModCtrl, "control": ModCtrl, "lctrl": ModCtrl, "rctrl": ModRightCtrl,
	"shift": ModShift, "lshift": ModShift, "rshift": ModRightShift,
	"alt": ModAlt, "lalt": ModAlt, "altgr": ModAltGr, "ralt": ModAltGr,
	"win": ModMeta, "super": ModMeta, "meta": ModMeta, "gui": ModMeta, "cmd": ModMeta,
	"lwin": ModMeta, "rwin": ModRightMeta,
}

// parseCombo turns "ctrl+alt+Delete", "win+x", "shift", "f11" into a
// modifier mask and up to 6 key codes. A single character is resolved
// through the layout from getLayout, which is only called when the combo
// has one (so "ctrl+z" presses the Z key; "ctrl+?" adds shift).
func parseCombo(combo string, getLayout func() (*layout, error)) (byte, []byte, error) {
	var mod byte
	var keys []byte
	parts := strings.Split(combo, "+")
	// "ctrl++" means ctrl and the plus key.
	if strings.HasSuffix(combo, "++") {
		parts = append(parts[:len(parts)-2], "+")
	}
	for _, p := range parts {
		if p == "" {
			return 0, nil, fmt.Errorf("bad combo %q", combo)
		}
		low := strings.ToLower(p)
		if m, ok := modifierNames[low]; ok {
			mod |= m
			continue
		}
		if k, ok := namedKeys[low]; ok {
			keys = append(keys, k)
			continue
		}
		if r := []rune(norm.NFC.String(p)); len(r) == 1 {
			l, err := getLayout()
			if err != nil {
				return 0, nil, err
			}
			s, err := l.comboKey(r[0])
			if err != nil {
				return 0, nil, err
			}
			mod |= s.mod
			keys = append(keys, s.key)
			continue
		}
		return 0, nil, fmt.Errorf("unknown key %q in combo %q", p, combo)
	}
	if len(keys) > 6 {
		return 0, nil, fmt.Errorf("combo %q has more than 6 keys", combo)
	}
	return mod, keys, nil
}
