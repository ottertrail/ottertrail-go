package ottertrail

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	hostVariable = "OTTERTRAIL_HOST"
	trackPath    = "/api/server-events"
	maxEvents    = 50
	// In code points, as the instance's JSON Schema counts them.
	maxEventName = 200
	maxPath      = 2048
	maxRelease   = 200
	// In UTF-16 code units, as JavaScript counts a string's length.
	maxProperties      = 30
	maxPropertyName    = 100
	maxPropertyText    = 500
	maxPropertiesBytes = 8192
	// The latest time that JavaScript's Date can hold, in milliseconds.
	maxOccurredAt  = 8_640_000_000_000_000
	defaultTimeout = 10 * time.Second
	attempts       = 3
	maxRetryAfter  = 30
	maxAnswer      = 64 << 10
)

// The tracker's names, which mean a page or a visit.
var reservedNames = map[string]bool{
	"pageview": true, "engagement": true, "experiment": true, "error": true,
	"outbound_link": true, "file_download": true, "not_found": true, "vitals": true,
}

var (
	environmentPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	uuidPattern        = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
)

// second is the unit of the waits between attempts. Tests make it shorter.
var second = time.Second

// A redirect would send the events, and the key, to another address.
var client = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// The errors of [Track] about its arguments wrap one of these, or one of the
// errors above. Test them with [errors.Is].
var (
	// ErrInvalidEvent means that there are no events or more than 50, or that
	// an event has a field that the instance refuses, apart from the user ID.
	ErrInvalidEvent = errors.New("ottertrail: the event is not valid")

	// ErrNoHost means that both Options.Host and OTTERTRAIL_HOST are empty,
	// or, for [NewClient], both ClientOptions.Host and OTTERTRAIL_HOST.
	ErrNoHost = errors.New("ottertrail: no host")

	// ErrInvalidOptions means that the host, the environment, the release, or
	// the time-out in [Options] or [ClientOptions] is not valid.
	ErrInvalidOptions = errors.New("ottertrail: the options are not valid")
)

// Event is an event of a signed-in user, which [Track] sends.
type Event struct {
	// Name is the event's name, such as "subscription_started": 1 to 200
	// characters, without control characters. The tracker's own names are
	// refused: pageview, engagement, experiment, error, outbound_link,
	// file_download, not_found, and vitals.
	Name string

	// UserID is the user's ID, the same one that the tracker sends. It is
	// trimmed as [SignUserID] trims it, and must then be 1 to 200 characters
	// on one line. For an integer ID, send its decimal text, such as
	// strconv.FormatInt(id, 10).
	UserID string

	// Properties are optional: at most 30, each with a name of 1 to 100
	// characters, and at most 8 KB as JSON. A value is a string of at most 500
	// characters, a finite number of any Go integer or float type, a bool, or
	// nil.
	Properties map[string]any

	// Path is optional, such as "/checkout": it starts with one "/" and has at
	// most 2,048 characters. The instance keeps only the path, without a query
	// or a fragment.
	Path string

	// OccurredAt is when the event happened. The zero time means now. The
	// instance does not store an event that is more than 24 hours old, and
	// refuses one that is more than 5 minutes ahead of its clock.
	OccurredAt time.Time

	// ID is a UUID that names the event, so that the instance stores it once.
	// Empty means a new random UUID, version 4. Track sends the same ID on
	// each of its own attempts. Set it yourself if you call Track again for
	// the same event.
	ID string
}

// Options are the options of [Track]. Every field is optional.
type Options struct {
	// Host is the address where the instance's dashboard opens, such as
	// https://name.ottertrail.app. Empty means the environment variable
	// OTTERTRAIL_HOST. It must be https, or http for localhost, 127.0.0.1, or
	// [::1], with no path, query, or fragment.
	Host string

	// SecretKey is the project's secret key. Empty means the environment
	// variable OTTERTRAIL_SECRET_KEY.
	SecretKey string

	// Environment is 1 to 64 letters, digits, ".", "_", or "-", and starts
	// with a letter or a digit. Empty means production.
	Environment string

	// Release is the release of your server, such as "api@2.3.0": at most 200
	// characters, without white space or control characters. Empty means none.
	Release string

	// Timeout is the limit of each attempt. Zero means 10 seconds.
	Timeout time.Duration
}

// Result is what the instance did with the events.
type Result struct {
	// Stored is the number of events that the instance stored. An event that
	// it had stored before, with the same ID, counts here too.
	Stored int `json:"stored"`

	// TooOld is the number of events that were more than 24 hours old, which
	// the instance did not store.
	TooOld int `json:"tooOld"`

	// Ignored is the number of events that the instance did not store because
	// of its plan, for example above the plan's events of the month.
	Ignored int `json:"ignored"`
}

// Error is the error of [Track] when the instance did not take the events:
// it refused them, or it could not be reached.
type Error struct {
	// StatusCode is the HTTP status of the answer, such as 400 or 503. It is 0
	// when no answer came: a network error, or the end of a time-out or of the
	// context.
	StatusCode int

	// Code is the instance's error code, such as "bad_event", "unknown_key",
	// or "unavailable". It is empty when the answer had none.
	Code string

	// Message is the instance's message, in English. It can be empty.
	Message string

	// Err is the error of the request when StatusCode is 0.
	Err error
}

func (e *Error) Error() string {
	if e.StatusCode == 0 {
		return "ottertrail: the events could not be sent: " + e.Err.Error()
	}
	text := fmt.Sprintf("ottertrail: the instance answered %d", e.StatusCode)
	if e.Code == "" && e.Message == "" {
		return text + " " + http.StatusText(e.StatusCode)
	}
	if e.Code != "" {
		text += " " + e.Code
	}
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

func (e *Error) Unwrap() error { return e.Err }

type batch struct {
	V           int         `json:"v"`
	Environment string      `json:"environment,omitempty"`
	Release     string      `json:"release,omitempty"`
	Events      []sentEvent `json:"events"`
}

type sentEvent struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	OccurredAt int64          `json:"occurredAt"`
	UserID     string         `json:"userId"`
	Path       string         `json:"path,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
}

// Track sends events of signed-in users from your server to the project, in
// one request, and returns what the instance did with them. Send 1 to 50
// events at a time.
//
// The events show in the project's Users and on each user's page, in
// Retention, and in Custom events. They have no visitor, so they are in none of
// the figures of Web analytics.
//
// Track checks the events and the options before it sends anything. Such an
// error wraps [ErrInvalidEvent], [ErrInvalidUserID], [ErrNoHost],
// [ErrInvalidOptions], [ErrNoSecretKey], or [ErrInvalidSecretKey].
//
// On a network error, a time-out, or an answer of 429 or 503, Track sends the
// same request again, up to 2 more times. It waits as long as the answer's
// Retry-After says, at most 30 seconds, or else 1 second and then 2 seconds.
// The events keep their IDs, so the instance stores each one once. When the
// instance refuses the events, or the last attempt fails, the error is an
// [*Error]. Track stops when ctx ends.
//
// No error contains the secret key.
func Track(ctx context.Context, events []Event, opts Options) (Result, error) {
	sent, err := cleanEvents(events, time.Now())
	if err != nil {
		return Result{}, err
	}
	endpoint, secretKey, timeout, err := opts.check()
	if err != nil {
		return Result{}, err
	}
	body, err := encode(batch{V: 1, Environment: opts.Environment, Release: opts.Release, Events: sent})
	if err != nil {
		return Result{}, err
	}
	for attempt := 1; ; attempt++ {
		result, retryAfter, err := post(ctx, endpoint, secretKey, body, timeout)
		if err == nil {
			return result, nil
		}
		retried := err.StatusCode == 0 || err.StatusCode == http.StatusTooManyRequests ||
			err.StatusCode == http.StatusServiceUnavailable
		if !retried || attempt == attempts || ctx.Err() != nil {
			return Result{}, err
		}
		if err := pause(ctx, attempt, retryAfter); err != nil {
			return Result{}, &Error{Err: err}
		}
	}
}

// pause waits after a failed attempt: retryAfter seconds when the answer had
// Retry-After, or else 1 second after the first attempt and 2 after the
// second. It returns the context's error when ctx ends first.
func pause(ctx context.Context, attempt, retryAfter int) error {
	wait := time.Duration(attempt) * second
	if retryAfter >= 0 {
		wait = time.Duration(retryAfter) * second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// post sends the body once. retryAfter is the answer's Retry-After in seconds,
// or -1 without one.
func post(ctx context.Context, endpoint, secretKey string, body []byte, timeout time.Duration) (result Result, retryAfter int, err *Error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if requestErr != nil {
		return Result{}, -1, &Error{Err: requestErr}
	}
	request.Header.Set("Authorization", "Bearer "+secretKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, requestErr := client.Do(request)
	if requestErr != nil {
		return Result{}, -1, &Error{Err: requestErr}
	}
	defer response.Body.Close()
	answer, readErr := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if readErr != nil {
		// A retry is safe: the events keep their IDs.
		return Result{}, -1, &Error{Err: readErr}
	}
	if response.StatusCode == http.StatusAccepted {
		if json.Unmarshal(answer, &result) != nil {
			return Result{}, -1, &Error{StatusCode: response.StatusCode, Message: "the answer is not the counts of the events"}
		}
		return result, -1, nil
	}
	var refusal struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	// An answer from a proxy can be anything: then it has no code.
	_ = json.Unmarshal(answer, &refusal)
	return Result{}, parseRetryAfter(response.Header.Get("Retry-After")),
		&Error{StatusCode: response.StatusCode, Code: refusal.Error, Message: refusal.Message}
}

// parseRetryAfter returns the seconds of a Retry-After header, at most 30, or
// -1 when it has none. The instance sends seconds, never a date.
func parseRetryAfter(header string) int {
	seconds, err := strconv.Atoi(strings.TrimSpace(header))
	if err != nil || seconds < 0 {
		return -1
	}
	return min(seconds, maxRetryAfter)
}

// check returns the endpoint, the secret key, and the time-out of each attempt.
func (opts Options) check() (endpoint, secretKey string, timeout time.Duration, err error) {
	origin, err := instanceOrigin(opts.Host, "Options.Host")
	if err != nil {
		return "", "", 0, err
	}

	secretKey = opts.SecretKey
	if secretKey == "" {
		secretKey = os.Getenv(secretKeyVariable)
	}
	if secretKey == "" {
		return "", "", 0, fmt.Errorf("%w: set %s, or pass Options.SecretKey", ErrNoSecretKey, secretKeyVariable)
	}
	if err := checkSecretKey(secretKey); err != nil {
		return "", "", 0, err
	}

	if opts.Environment != "" && !environmentPattern.MatchString(opts.Environment) {
		return "", "", 0, fmt.Errorf("%w: Environment must be 1 to 64 letters, digits, \".\", \"_\", or \"-\", and start with a letter or a digit", ErrInvalidOptions)
	}
	if opts.Release != "" && !isRelease(opts.Release) {
		return "", "", 0, fmt.Errorf("%w: Release must be 1 to %d characters, without spaces or control characters", ErrInvalidOptions, maxRelease)
	}
	timeout = opts.Timeout
	if timeout < 0 {
		return "", "", 0, fmt.Errorf("%w: Timeout must not be negative", ErrInvalidOptions)
	}
	if timeout == 0 {
		timeout = defaultTimeout
	}
	return origin + trackPath, secretKey, timeout, nil
}

// instanceOrigin returns the origin of host, or of OTTERTRAIL_HOST when host
// is empty. option names the field of host in the errors.
func instanceOrigin(host, option string) (string, error) {
	name := option
	if host == "" {
		host, name = os.Getenv(hostVariable), hostVariable
	}
	if host == "" {
		return "", fmt.Errorf("%w: set %s, or pass %s, to the address where the instance's dashboard opens, such as https://name.ottertrail.app", ErrNoHost, hostVariable, option)
	}
	origin, problem := parseOrigin(host)
	if problem != "" {
		return "", fmt.Errorf("%w: %s %s. Use the address where the instance's dashboard opens, such as https://name.ottertrail.app", ErrInvalidOptions, name, problem)
	}
	return origin, nil
}

// parseOrigin returns the origin of an instance's address, or what is wrong
// with it.
func parseOrigin(text string) (origin, problem string) {
	u, err := url.Parse(text)
	if err != nil || u.Opaque != "" || u.Host == "" {
		return "", "is not a URL"
	}
	host := strings.ToLower(u.Hostname())
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return "", "must start with https:// (http:// only for localhost)"
	}
	if u.User != nil {
		return "", "must not have a user name or a password"
	}
	if (u.Path != "" && u.Path != "/") || strings.ContainsAny(text, "?#") {
		return "", "must have no path, query, or fragment"
	}
	return u.Scheme + "://" + u.Host, ""
}

// isRelease reports whether release follows the tracker's rule for
// data-release, which the instance checks too.
func isRelease(release string) bool {
	if !utf8.ValidString(release) || utf8.RuneCountInString(release) > maxRelease {
		return false
	}
	for _, r := range release {
		// JavaScript's \s is the set that String.prototype.trim removes.
		if isTrimmed(r) || unicode.Is(unicode.Cc, r) {
			return false
		}
	}
	return true
}

func cleanEvents(events []Event, now time.Time) ([]sentEvent, error) {
	if len(events) == 0 || len(events) > maxEvents {
		return nil, fmt.Errorf("%w: send 1 to %d events at a time, not %d", ErrInvalidEvent, maxEvents, len(events))
	}
	sent := make([]sentEvent, len(events))
	for i, event := range events {
		invalid := func(format string, args ...any) error {
			return fmt.Errorf("%w: events[%d]: "+format, append([]any{ErrInvalidEvent, i}, args...)...)
		}
		if !isText(event.Name) || hasControl(event.Name) || utf8.RuneCountInString(event.Name) > maxEventName || event.Name == "" {
			return nil, invalid("the name must be 1 to %d characters, without control characters", maxEventName)
		}
		if reservedNames[event.Name] {
			return nil, invalid("the name %q is the tracker's. Use another name", event.Name)
		}
		userID, problem := trimUserID(event.UserID)
		if problem != "" {
			return nil, fmt.Errorf("%w: events[%d]: %s", ErrInvalidUserID, i, problem)
		}
		properties, problem := cleanProperties(event.Properties)
		if problem != "" {
			return nil, invalid("%s", problem)
		}
		if event.Path != "" && !isPath(event.Path) {
			return nil, invalid("the path must start with one /, such as /checkout, and have at most %d characters, without control characters", maxPath)
		}
		occurredAt := now
		if !event.OccurredAt.IsZero() {
			occurredAt = event.OccurredAt
		}
		milliseconds := occurredAt.UnixMilli()
		if milliseconds < 0 || milliseconds > maxOccurredAt {
			return nil, invalid("OccurredAt must not be before 1970")
		}
		id := event.ID
		if id == "" {
			id = newUUID()
		} else if !uuidPattern.MatchString(id) {
			return nil, invalid("the ID must be a UUID, or empty")
		}
		sent[i] = sentEvent{
			ID:         id,
			Name:       event.Name,
			OccurredAt: milliseconds,
			UserID:     userID,
			Path:       event.Path,
			Properties: properties,
		}
	}
	return sent, nil
}

// cleanProperties returns the properties as the instance reads them, with
// every number as a float64, or what is wrong with them.
func cleanProperties(properties map[string]any) (map[string]any, string) {
	if len(properties) == 0 {
		return nil, ""
	}
	if len(properties) > maxProperties {
		return nil, fmt.Sprintf("it has %d properties, and at most %d are allowed", len(properties), maxProperties)
	}
	clean := make(map[string]any, len(properties))
	// U+2028 and U+2029 are 3 bytes in JavaScript's JSON, but Go escapes them
	// in 6.
	separators := 0
	for name, value := range properties {
		if !isText(name) || name == "" || utf16Length(name) > maxPropertyName {
			return nil, fmt.Sprintf("a property name must be 1 to %d characters", maxPropertyName)
		}
		separators += countSeparators(name)
		switch v := value.(type) {
		case nil, bool:
			clean[name] = v
		case string:
			if !isText(v) || utf16Length(v) > maxPropertyText {
				return nil, fmt.Sprintf("the property %q must be at most %d characters", name, maxPropertyText)
			}
			separators += countSeparators(v)
			clean[name] = v
		default:
			number, ok := toFloat(value)
			if !ok {
				return nil, fmt.Sprintf("the property %q must be a string, a number, a bool, or nil, not %T", name, value)
			}
			if math.IsNaN(number) || math.IsInf(number, 0) {
				return nil, fmt.Sprintf("the property %q must be a finite number", name)
			}
			clean[name] = number
		}
	}
	text, err := encode(clean)
	if err != nil || len(text)-3*separators > maxPropertiesBytes {
		return nil, fmt.Sprintf("the properties must be at most %d bytes as JSON", maxPropertiesBytes)
	}
	return clean, ""
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// isPath reports whether the instance takes path: one "/" first, at most 2,048
// characters, and no control characters.
func isPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") &&
		isText(path) && !hasControl(path) && utf8.RuneCountInString(path) <= maxPath
}

// isText reports whether PostgreSQL can store text: valid UTF-8, without NUL.
func isText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func hasControl(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Cc, r) }) >= 0
}

func utf16Length(text string) int {
	length := 0
	for _, r := range text {
		length += utf16.RuneLen(r)
	}
	return length
}

func countSeparators(text string) int {
	return strings.Count(text, " ") + strings.Count(text, " ")
}

// encode returns the JSON of value as JavaScript writes it, apart from U+2028
// and U+2029: without escaping <, >, and &.
func encode(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// newUUID returns a random UUID, version 4.
func newUUID() string {
	var b [16]byte
	// It never returns an error: it ends the program instead.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
