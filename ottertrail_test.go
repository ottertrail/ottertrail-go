package ottertrail_test

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/ottertrail/ottertrail-go"
)

// Built from parts, so that secret scanners do not flag it.
var key = "sk_" + strings.Repeat("0123456789abcdef", 4)

const signature42 = "f9ce1dc62773e0138b4971fbc75acaf0986230df854d6e38a0f2758850c4cb87"

const (
	lengthMessage     = "ottertrail: the user ID is not valid: it must be 1 to 200 characters after trimming"
	controlMessage    = "ottertrail: the user ID is not valid: it must not contain control characters"
	utf8Message       = "ottertrail: the user ID is not valid: it is not valid UTF-8"
	noKeyEnvMessage   = "ottertrail: no secret key: set OTTERTRAIL_SECRET_KEY, or pass the key to SignUserIDWithKey"
	noKeyMessage      = "ottertrail: no secret key"
	invalidKeyMessage = "ottertrail: the secret key is not valid: use the project's secret key, sk_ followed by 64 lower-case hex characters"
)

func sign(t *testing.T, userID string) string {
	t.Helper()
	signature, err := ottertrail.SignUserIDWithKey(userID, key)
	if err != nil {
		t.Fatalf("SignUserIDWithKey(%q) returned the error %q", userID, err)
	}
	return signature
}

// refuse checks that the error wraps target, and has the message want.
func refuse(t *testing.T, signature string, err error, target error, want string) {
	t.Helper()
	if signature != "" {
		t.Errorf("returned the signature %q with the error %v", signature, err)
	}
	if !errors.Is(err, target) {
		t.Fatalf("the error %v does not wrap %v", err, target)
	}
	if err.Error() != want {
		t.Errorf("the error is %q, want %q", err, want)
	}
}

func TestVectors(t *testing.T) {
	tests := []struct{ userID, want string }{
		{"42", signature42},
		{"user@example.com", "4a1777f1ad4fb8ee4b44e04b5081e89d8c75aabca731fa56ac80f0c2151f73f4"},
		{"Zo\u00eb \U0001F9A6", "2f8475f9513fbc564fd2780ed4a1b2d78af6c8ea0a549112310cdc2a87914982"},
		// An integer, as its decimal text.
		{strconv.FormatInt(42, 10), signature42},
		{"  42 ", signature42},
		{" \u3000\ufeff42 \t", signature42},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.userID), func(t *testing.T) {
			if got := sign(t, tt.userID); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestTrim(t *testing.T) {
	// JavaScript's String.prototype.trim removes these, and nothing else.
	const trimmed = "\u0009\u000a\u000b\u000c\u000d \u00a0\u1680" +
		"\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a" +
		"\u2028\u2029\u202f\u205f\u3000\ufeff"
	t.Run("every character of the set, at both ends", func(t *testing.T) {
		if got := sign(t, trimmed+"42"+trimmed); got != signature42 {
			t.Errorf("got %s, want %s", got, signature42)
		}
	})
	t.Run("one at a time", func(t *testing.T) {
		for _, r := range trimmed {
			if got := sign(t, string(r)+"42"+string(r)); got != signature42 {
				t.Errorf("%U is not trimmed", r)
			}
		}
	})
	t.Run("not inside the ID", func(t *testing.T) {
		if sign(t, "4 2") == sign(t, "42") || sign(t, "4\u00a02") == sign(t, "42") {
			t.Error("a space inside the ID was removed")
		}
	})
	// unicode.IsSpace has U+0085, which is a control character: the tracker
	// keeps it, so it is refused.
	t.Run("U+0085 is kept, and refused", func(t *testing.T) {
		signature, err := ottertrail.SignUserIDWithKey("\u008542\u0085", key)
		refuse(t, signature, err, ottertrail.ErrInvalidUserID, controlMessage)
	})
	// Neither white space nor a control character, so it is signed as it is.
	// The signature was made with the JavaScript SDK.
	t.Run("U+200B is kept, and signed", func(t *testing.T) {
		const want = "9ad3a21c3a42624136486c706c4795fe93751310167443c5b869cda06a648d81"
		if got := sign(t, "\u200b42"); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
}

func TestLength(t *testing.T) {
	otter := "\U0001F9A6" // 2 UTF-16 code units
	accepted := []string{
		strings.Repeat("a", 200),
		strings.Repeat(otter, 100),
		strings.Repeat(otter, 99) + "aa",
		// 400 bytes, but 200 code units.
		strings.Repeat("\u00e9", 200),
		" " + strings.Repeat("a", 200) + "\u3000",
	}
	for _, userID := range accepted {
		t.Run(fmt.Sprintf("accepts %d bytes", len(userID)), func(t *testing.T) {
			sign(t, userID)
		})
	}
	t.Run("counts after trimming", func(t *testing.T) {
		if sign(t, " "+strings.Repeat("a", 200)+" ") != sign(t, strings.Repeat("a", 200)) {
			t.Error("the trimmed ID was not the one signed")
		}
	})

	refused := []string{
		strings.Repeat("a", 201),
		strings.Repeat(otter, 100) + "a",
		strings.Repeat(otter, 99) + "aaa",
		strings.Repeat("\u00e9", 201),
		// Empty and blank IDs.
		"",
		"   ",
		"\n\t",
		"\u3000\ufeff\u00a0",
	}
	for _, userID := range refused {
		t.Run(fmt.Sprintf("refuses %.20q", userID), func(t *testing.T) {
			signature, err := ottertrail.SignUserIDWithKey(userID, key)
			refuse(t, signature, err, ottertrail.ErrInvalidUserID, lengthMessage)
		})
	}
}

func TestControlCharacters(t *testing.T) {
	for _, userID := range []string{"a\x00b", "a\nb", "4\r2", "a\x7fb", "a\u0080b", "a\u009fb", "\x1b[31m42"} {
		t.Run(fmt.Sprintf("%q", userID), func(t *testing.T) {
			signature, err := ottertrail.SignUserIDWithKey(userID, key)
			refuse(t, signature, err, ottertrail.ErrInvalidUserID, controlMessage)
		})
	}
	// Characters of other categories, which JavaScript does not refuse either.
	for _, userID := range []string{"a\u00adb", "a\u200db", "a\ufffdb", "a\U000e0001b"} {
		t.Run(fmt.Sprintf("accepts %q", userID), func(t *testing.T) {
			sign(t, userID)
		})
	}
}

// A Go string can hold bytes that are not UTF-8, such as a surrogate that is
// encoded alone. JavaScript has no such string, and the tracker could not send
// it.
func TestInvalidUTF8(t *testing.T) {
	for _, userID := range []string{
		"a\xed\xa0\xbdb",           // U+D83D, a high surrogate alone
		"a\xed\xb2\xa6",            // U+DCA6, a low surrogate alone
		"\xed\xa0\xbd\xed\xb2\xa6", // U+1F9A6 as two encoded surrogates
		"\xff42",
		"42\xc3",
		"42 \xff",
		"\xc0\xb0", // an overlong "0"
	} {
		t.Run(fmt.Sprintf("%q", userID), func(t *testing.T) {
			signature, err := ottertrail.SignUserIDWithKey(userID, key)
			refuse(t, signature, err, ottertrail.ErrInvalidUserID, utf8Message)
		})
	}
}

// JavaScript refuses a number beyond its safe integers, but the attribute
// data-user-id is always text. So the text of any integer is signed, as the
// JavaScript SDK signs it.
func TestIntegers(t *testing.T) {
	tests := []struct {
		id   int64
		want string
	}{
		{0, ""},
		{-7, ""},
		{1<<53 - 1, ""},
		{-(1<<53 - 1), ""},
		{1 << 53, ""},
		// Made with the JavaScript SDK, from the text.
		{math.MaxInt64, "d8e70394c78c05768db9747b59e83242c9f1b1734ceee9a8449ac9d8c61d88f9"},
		{math.MinInt64, ""},
	}
	for _, tt := range tests {
		text := strconv.FormatInt(tt.id, 10)
		t.Run(text, func(t *testing.T) {
			got := sign(t, text)
			if tt.want != "" && got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSecretKeyFromEnvironment(t *testing.T) {
	t.Run("is the default", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_SECRET_KEY", key)
		got, err := ottertrail.SignUserID("42")
		if err != nil || got != signature42 {
			t.Errorf("got %q and %v, want %s", got, err, signature42)
		}
	})

	t.Run("an argument wins over it", func(t *testing.T) {
		other := "sk_" + strings.Repeat("f", 64)
		t.Setenv("OTTERTRAIL_SECRET_KEY", other)
		if got := sign(t, "42"); got != signature42 {
			t.Errorf("got %s, want %s", got, signature42)
		}
		fromEnvironment, err := ottertrail.SignUserID("42")
		if err != nil || fromEnvironment == signature42 {
			t.Errorf("SignUserID did not use the environment's key: %q and %v", fromEnvironment, err)
		}
	})

	t.Run("not set", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_SECRET_KEY", "")
		if err := os.Unsetenv("OTTERTRAIL_SECRET_KEY"); err != nil {
			t.Fatal(err)
		}
		signature, err := ottertrail.SignUserID("42")
		refuse(t, signature, err, ottertrail.ErrNoSecretKey, noKeyEnvMessage)
	})

	t.Run("empty", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_SECRET_KEY", "")
		signature, err := ottertrail.SignUserID("42")
		refuse(t, signature, err, ottertrail.ErrNoSecretKey, noKeyEnvMessage)
	})

	t.Run("not valid, and not printed", func(t *testing.T) {
		invalid := "sk_" + strings.Repeat("g", 64)
		t.Setenv("OTTERTRAIL_SECRET_KEY", invalid)
		signature, err := ottertrail.SignUserID("42")
		refuse(t, signature, err, ottertrail.ErrInvalidSecretKey, invalidKeyMessage)
		checkNotShown(t, err, invalid)
	})

	t.Run("the ID is checked first", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_SECRET_KEY", "")
		signature, err := ottertrail.SignUserID(" ")
		refuse(t, signature, err, ottertrail.ErrInvalidUserID, lengthMessage)
	})
}

func TestSecretKeyArgument(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_SECRET_KEY", key)
		signature, err := ottertrail.SignUserIDWithKey("42", "")
		refuse(t, signature, err, ottertrail.ErrNoSecretKey, noKeyMessage)
	})

	invalid := []string{
		key[3:], // without its prefix
		"sk_" + strings.ToUpper(key[3:]),
		"SK_" + key[3:],
		"pk_" + key[3:],
		"sk-" + key[3:],
		key + "0",
		key[:len(key)-1],
		" " + key,
		key + "\n",
		key[:len(key)-1] + "g",
		key[:len(key)-1] + "\xff",
		key[:len(key)-2] + "\u00e9", // 67 bytes, but not hex
		"sk_" + strings.Repeat("\uff10", 64),
		"sk_not-a-secret-key",
		"sk_",
	}
	for i, secretKey := range invalid {
		t.Run(fmt.Sprintf("refuses invalid key %d, and does not print it", i), func(t *testing.T) {
			signature, err := ottertrail.SignUserIDWithKey("42", secretKey)
			refuse(t, signature, err, ottertrail.ErrInvalidSecretKey, invalidKeyMessage)
			checkNotShown(t, err, secretKey)
		})
	}

	t.Run("the ID is checked first", func(t *testing.T) {
		signature, err := ottertrail.SignUserIDWithKey("", "x")
		refuse(t, signature, err, ottertrail.ErrInvalidUserID, lengthMessage)
		signature, err = ottertrail.SignUserIDWithKey("a\x00", "")
		refuse(t, signature, err, ottertrail.ErrInvalidUserID, controlMessage)
	})
}

// checkNotShown checks every way the error can be printed. A key shorter than
// 8 bytes, such as "sk_", is in the message's own text, so it is not checked.
func checkNotShown(t *testing.T, err error, secretKey string) {
	t.Helper()
	var parts []string
	if trimmed := strings.TrimSpace(secretKey); len(trimmed) >= 8 {
		parts = append(parts, trimmed)
	}
	if len(secretKey) >= 20 {
		parts = append(parts, secretKey[3:20])
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		text := fmt.Sprintf(format, err)
		for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
			text += fmt.Sprintf(format, e)
		}
		for _, part := range parts {
			if strings.Contains(text, part) || strings.Contains(text, fmt.Sprintf("%x", part)) {
				t.Errorf("%s shows the key: %s", format, text)
			}
		}
	}
}

func TestErrorsAreDistinct(t *testing.T) {
	sentinels := []error{
		ottertrail.ErrInvalidUserID, ottertrail.ErrNoSecretKey, ottertrail.ErrInvalidSecretKey,
		ottertrail.ErrInvalidEvent, ottertrail.ErrNoHost, ottertrail.ErrInvalidOptions,
		ottertrail.ErrNoAPIKey, ottertrail.ErrInvalidAPIKey, ottertrail.ErrInvalidArgument,
	}
	for i, a := range sentinels {
		for j, b := range sentinels {
			if (i == j) != errors.Is(a, b) {
				t.Errorf("errors.Is(%v, %v) = %v", a, b, errors.Is(a, b))
			}
		}
	}
}
