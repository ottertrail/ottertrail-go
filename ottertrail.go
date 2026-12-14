// Package ottertrail is the Go SDK for Ottertrail, web analytics and error
// tracking.
//
// [SignUserID] signs the ID of a signed-in user on your server, so that
// Ottertrail can trust that the ID came from you. Put the ID and its signature
// on the tracker's script tag, in data-user-id and data-user-signature.
//
// [Track] sends events of signed-in users from your server, such as a payment
// or a cancelled subscription.
//
// Both use the project's secret key. Keep it on the server: anyone who has it
// can send events with any user ID.
//
// [Client] reads and changes the instance's data through its API, at /api/v1,
// with a person's API key. It has one method for each operation of the API.
package ottertrail

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	secretKeyVariable = "OTTERTRAIL_SECRET_KEY"
	secretKeyPrefix   = "sk_"
	// In UTF-16 code units, as JavaScript counts a string's length.
	maxUserID = 200
)

// The errors of [SignUserID] and [SignUserIDWithKey] wrap one of these, and so
// do the errors of [Track] about its arguments. Test them with [errors.Is]. No
// error contains the secret key.
var (
	// ErrInvalidUserID means that the user ID is not valid UTF-8, is empty or
	// longer than 200 UTF-16 code units after trimming, or contains a control
	// character.
	ErrInvalidUserID = errors.New("ottertrail: the user ID is not valid")

	// ErrNoSecretKey means that OTTERTRAIL_SECRET_KEY is not set or is empty,
	// or that the key passed to [SignUserIDWithKey] is empty. For [Track], it
	// means that both Options.SecretKey and OTTERTRAIL_SECRET_KEY are empty.
	ErrNoSecretKey = errors.New("ottertrail: no secret key")

	// ErrInvalidSecretKey means that the secret key is not sk_ followed by 64
	// lower-case hex characters.
	ErrInvalidSecretKey = errors.New("ottertrail: the secret key is not valid")
)

// SignUserID signs the ID of a signed-in user with the project's secret key,
// which it reads from the environment variable OTTERTRAIL_SECRET_KEY on each
// call. It returns the HMAC-SHA256 of the trimmed ID, as 64 lower-case hex
// characters.
//
// Put the signature in the page beside the ID: in data-user-signature on the
// tracker's script tag, or as the second argument of
// ottertrail.identify(id, signature).
//
// The ID must be valid UTF-8, and it is cleaned as the tracker cleans it. It is
// trimmed of the white space that JavaScript's String.prototype.trim removes,
// which is not the set that [strings.TrimSpace] removes. Then it must be 1 to
// 200 UTF-16 code units long: a character above U+FFFF, such as an emoji,
// counts 2. It must not contain control characters. For an integer ID, sign
// its decimal text, such as strconv.FormatInt(id, 10), and put the same text in
// the page.
//
// The ID is checked before the key. An error wraps [ErrInvalidUserID],
// [ErrNoSecretKey], or [ErrInvalidSecretKey].
func SignUserID(userID string) (string, error) {
	id, err := cleanUserID(userID)
	if err != nil {
		return "", err
	}
	secretKey := os.Getenv(secretKeyVariable)
	if secretKey == "" {
		return "", fmt.Errorf("%w: set %s, or pass the key to SignUserIDWithKey", ErrNoSecretKey, secretKeyVariable)
	}
	return sign(id, secretKey)
}

// SignUserIDWithKey is [SignUserID] with a secret key that the caller passes,
// for example from its own configuration. It does not read the environment.
func SignUserIDWithKey(userID, secretKey string) (string, error) {
	id, err := cleanUserID(userID)
	if err != nil {
		return "", err
	}
	if secretKey == "" {
		return "", ErrNoSecretKey
	}
	return sign(id, secretKey)
}

// cleanUserID returns the text that the tracker sends for userID, which is the
// text that the instance checks the signature against.
func cleanUserID(userID string) (string, error) {
	id, problem := trimUserID(userID)
	if problem != "" {
		return "", fmt.Errorf("%w: %s", ErrInvalidUserID, problem)
	}
	return id, nil
}

// trimUserID returns the cleaned ID, or what is wrong with userID.
func trimUserID(userID string) (id, problem string) {
	// A valid UTF-8 string has no surrogates, so this also refuses what
	// JavaScript calls unpaired surrogates.
	if !utf8.ValidString(userID) {
		return "", "it is not valid UTF-8"
	}
	id = strings.TrimFunc(userID, isTrimmed)
	length, control := 0, false
	for _, r := range id {
		length += utf16.RuneLen(r)
		control = control || unicode.Is(unicode.Cc, r)
	}
	if length == 0 || length > maxUserID {
		return "", fmt.Sprintf("it must be 1 to %d characters after trimming", maxUserID)
	}
	if control {
		return "", "it must not contain control characters"
	}
	return id, ""
}

// isTrimmed reports whether JavaScript's String.prototype.trim removes r: the
// WhiteSpace and LineTerminator characters of ECMAScript. Unlike
// unicode.IsSpace, it includes U+FEFF and excludes U+0085.
func isTrimmed(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00a0', '\u1680',
		'\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	}
	return '\u2000' <= r && r <= '\u200a'
}

func sign(id, secretKey string) (string, error) {
	if err := checkSecretKey(secretKey); err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func checkSecretKey(secretKey string) error {
	// The message never includes the key: it is a secret.
	if !isSecretKey(secretKey) {
		return fmt.Errorf("%w: use the project's secret key, sk_ followed by 64 lower-case hex characters", ErrInvalidSecretKey)
	}
	return nil
}

// isSecretKey reports whether secretKey matches ^sk_[0-9a-f]{64}$.
func isSecretKey(secretKey string) bool {
	hexPart, found := strings.CutPrefix(secretKey, secretKeyPrefix)
	return found && isLowerHex(hexPart, 64)
}

// isLowerHex reports whether text is length lower-case hex characters.
func isLowerHex(text string, length int) bool {
	if len(text) != length {
		return false
	}
	for i := range len(text) {
		c := text[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
