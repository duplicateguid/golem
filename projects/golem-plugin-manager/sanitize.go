package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

// blankBraille is the braille pattern with no dots, which is drawn as a space.
const blankBraille = '⠀'

// Every string the screen shows may come from a remote repo. Each document is
// cleaned once, as it is decoded, so no view has to remember to.

// cleanText drops the control characters but newlines, and the characters
// that reorder text, so that remote text can neither drive the terminal nor
// misrepresent itself. Nothing printable is removed: a hook shown for consent
// keeps everything it would run.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
}

// revealText is s with every character that does not show itself written as
// an escape: control characters but newlines, format characters (the ones
// that reorder text or take no space), other characters drawn as nothing
// (default ignorables, variation selectors and the blank braille pattern) and
// spaces other than the plain one. It is how a hook is shown for consent:
// cleanText would drop such characters, so what is shown would not be what
// runs.
func revealText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == ' ':
			b.WriteRune(r)
		case r < utf8.RuneSelf && unicode.IsControl(r):
			_, _ = fmt.Fprintf(&b, `\x%02x`, r)
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.IsSpace(r),
			r == utf8.RuneError, r == blankBraille,
			unicode.In(r, unicode.Co, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			_, _ = fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// revealConsent replaces the hook texts of every consent in doc, which decode
// cleaned, with the revealed texts of the document as it was written.
func revealConsent(out []byte, doc *ActionDoc) {
	var raw ActionDoc
	if json.Unmarshal(out, &raw) != nil || len(raw.Results) != len(doc.Results) {
		return
	}
	for i, r := range raw.Results {
		c := doc.Results[i].Consent
		if r.Consent == nil || c == nil {
			continue
		}
		c.Hooks = Hooks{Install: revealText(r.Consent.Hooks.Install), Update: revealText(r.Consent.Hooks.Update)}
		c.hashes = nil
		for _, text := range []string{r.Consent.Hooks.Install, r.Consent.Hooks.Update} {
			if text != "" {
				c.hashes = append(c.hashes, hookHash(text))
			}
		}
		c.WorkingDir = revealText(r.Consent.WorkingDir)
		c.Approved = map[string]string{}
		for kind, text := range r.Consent.Approved {
			c.Approved[revealText(kind)] = revealText(text)
		}
	}
}

// hookHash is the SHA-256 of a hook's text as the core compares it: each
// line's trailing spaces and tabs trimmed, and nothing else, which is all the
// whitespace sh knows (spec §5.6, §5.9).
func hookHash(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// oneLine is cleanText on a single line.
func oneLine(s string) string { return strings.Join(strings.Fields(cleanText(s)), " ") }

// sanitize cleans every string reachable from the value doc points to.
func sanitize(doc any) { sanitizeValue(reflect.ValueOf(doc)) }

func sanitizeValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			sanitizeValue(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			sanitizeValue(v.Field(i))
		}
	case reflect.Slice:
		for i := range v.Len() {
			sanitizeValue(v.Index(i))
		}
	case reflect.Map:
		sanitizeMap(v)
	case reflect.String:
		if v.CanSet() {
			v.SetString(cleanText(v.String()))
		}
	default: // numbers and booleans hold no text
	}
}

// sanitizeMap cleans the keys and values of a map, which cannot be set in
// place.
func sanitizeMap(v reflect.Value) {
	for _, k := range v.MapKeys() {
		copied := reflect.New(v.Type().Elem()).Elem()
		copied.Set(v.MapIndex(k))
		sanitizeValue(copied)
		key := k
		if k.Kind() == reflect.String {
			key = reflect.New(k.Type()).Elem()
			key.SetString(cleanText(k.String()))
			v.SetMapIndex(k, reflect.Value{})
		}
		v.SetMapIndex(key, copied)
	}
}
