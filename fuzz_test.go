package ottertrail_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/ottertrail/ottertrail-go"
)

// FuzzSignUserIDWithKey checks the package against a reference that follows
// the rules as the tracker applies them in JavaScript: on UTF-16 code units.
func FuzzSignUserIDWithKey(f *testing.F) {
	for _, userID := range []string{
		"42", "user@example.com", "Zo\u00eb \U0001F9A6", "  42 ", " \u3000\ufeff42 \t",
		"", " ", "\u0085", "\u008542", "\u200b42", "\u180e42", "a\x00b", "a\u009fb",
		"\xed\xa0\xbd", "\xff", strings.Repeat("\U0001F9A6", 100), strings.Repeat("\U0001F9A6", 100) + "a",
		strings.Repeat("a", 200), " " + strings.Repeat("a", 200) + "\u2028",
	} {
		f.Add(userID, key)
	}
	for _, secretKey := range []string{"", "x", key[3:], key + "\n", "sk_" + strings.ToUpper(key[3:])} {
		f.Add("42", secretKey)
	}

	messages := map[string]bool{
		lengthMessage: true, controlMessage: true, utf8Message: true,
		noKeyMessage: true, invalidKeyMessage: true,
	}
	f.Fuzz(func(t *testing.T, userID, secretKey string) {
		got, err := ottertrail.SignUserIDWithKey(userID, secretKey)
		want, wantErr := reference(userID, secretKey)
		if wantErr != nil {
			if got != "" || !errors.Is(err, wantErr) {
				t.Fatalf("SignUserIDWithKey(%q, %q) = %q, %v; want the error %v", userID, secretKey, got, err, wantErr)
			}
			// Each message is one of a fixed few, so none can show the key.
			if !messages[err.Error()] {
				t.Fatalf("unexpected message %q", err)
			}
			return
		}
		if err != nil || got != want {
			t.Fatalf("SignUserIDWithKey(%q, %q) = %q, %v; want %q", userID, secretKey, got, err, want)
		}
	})
}

var referenceKey = regexp.MustCompile(`^sk_[0-9a-f]{64}$`)

// What String.prototype.trim removes, as UTF-16 code units.
var referenceWhiteSpace = map[uint16]bool{
	0x0009: true, 0x000a: true, 0x000b: true, 0x000c: true, 0x000d: true, 0x0020: true,
	0x00a0: true, 0x1680: true, 0x2000: true, 0x2001: true, 0x2002: true, 0x2003: true,
	0x2004: true, 0x2005: true, 0x2006: true, 0x2007: true, 0x2008: true, 0x2009: true,
	0x200a: true, 0x2028: true, 0x2029: true, 0x202f: true, 0x205f: true, 0x3000: true,
	0xfeff: true,
}

func reference(userID, secretKey string) (string, error) {
	// Converting to runes replaces each byte that is not UTF-8 with U+FFFD, so
	// the text survives the round trip only when it is UTF-8.
	runes := []rune(userID)
	if string(runes) != userID {
		return "", ottertrail.ErrInvalidUserID
	}
	units := utf16.Encode(runes)
	for len(units) > 0 && referenceWhiteSpace[units[0]] {
		units = units[1:]
	}
	for len(units) > 0 && referenceWhiteSpace[units[len(units)-1]] {
		units = units[:len(units)-1]
	}
	if len(units) < 1 || len(units) > 200 {
		return "", ottertrail.ErrInvalidUserID
	}
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u <= 0x1f || 0x7f <= u && u <= 0x9f: // Cc
			return "", ottertrail.ErrInvalidUserID
		case 0xd800 <= u && u <= 0xdbff && i+1 < len(units) && 0xdc00 <= units[i+1] && units[i+1] <= 0xdfff:
			i++ // a pair
		case 0xd800 <= u && u <= 0xdfff: // Cs: a surrogate alone
			return "", ottertrail.ErrInvalidUserID
		}
	}
	if secretKey == "" {
		return "", ottertrail.ErrNoSecretKey
	}
	if !referenceKey.MatchString(secretKey) {
		return "", ottertrail.ErrInvalidSecretKey
	}
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte(string(utf16.Decode(units))))
	return hex.EncodeToString(mac.Sum(nil)), nil
}
