package ottertrail_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ottertrail/ottertrail-go"
)

// instance is a test server that records each request and answers with the
// next of its answers, and with the last one after them.
type instance struct {
	*httptest.Server
	mu       sync.Mutex
	requests []recorded
	answers  []answer
}

type recorded struct {
	at     time.Time
	method string
	header http.Header
	path   string
	// rawPath is the path as it was sent, with its escapes.
	rawPath string
	query   string
	body    []byte
}

type answer struct {
	status     int
	body       string
	retryAfter string
	// hang waits until the request ends, as an instance that does not answer.
	hang bool
}

var accepted = answer{status: 202, body: `{"stored":1,"tooOld":0,"ignored":0}`}

func newInstance(t *testing.T, answers ...answer) *instance {
	t.Helper()
	in := &instance{answers: answers}
	in.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		in.mu.Lock()
		in.requests = append(in.requests, recorded{time.Now(), r.Method, r.Header.Clone(), r.URL.Path, r.URL.EscapedPath(), r.URL.RawQuery, body})
		a := in.answers[min(len(in.requests), len(in.answers))-1]
		in.mu.Unlock()
		if a.hang {
			<-r.Context().Done()
			return
		}
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(in.Close)
	return in
}

func (in *instance) sent() []recorded {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]recorded(nil), in.requests...)
}

func (in *instance) options() ottertrail.Options {
	return ottertrail.Options{Host: in.URL, SecretKey: key}
}

func event() ottertrail.Event {
	return ottertrail.Event{Name: "subscription_started", UserID: "42"}
}

func shortWaits(t *testing.T) {
	t.Cleanup(ottertrail.SetSecond(10 * time.Millisecond))
}

func TestTrackSendsTheBatch(t *testing.T) {
	in := newInstance(t, answer{status: 202, body: `{"stored":1,"tooOld":2,"ignored":3}`})
	occurredAt := time.UnixMilli(1796457690086)
	opts := in.options()
	opts.Environment = "staging"
	opts.Release = "api@2.3.0"
	result, err := ottertrail.Track(context.Background(), []ottertrail.Event{{
		ID:         "0b6e3c1a-5f3d-4c2b-9a8e-7d6f5e4c3b2a",
		Name:       "subscription_started",
		UserID:     " 42　",
		Path:       "/checkout",
		OccurredAt: occurredAt,
		Properties: map[string]any{
			"plan": "team <b>&", "seats": 3, "price": float32(9.5), "trial": false,
			"coupon": nil, "big": uint64(1 << 60), "small": int8(-3),
		},
	}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := (ottertrail.Result{Stored: 1, TooOld: 2, Ignored: 3}); result != want {
		t.Errorf("got %+v, want %+v", result, want)
	}

	requests := in.sent()
	if len(requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(requests))
	}
	r := requests[0]
	// Every number is a float64, which Go writes as JavaScript does: 2^60 as
	// 1152921504606847000.
	const want = `{"v":1,"environment":"staging","release":"api@2.3.0","events":[` +
		`{"id":"0b6e3c1a-5f3d-4c2b-9a8e-7d6f5e4c3b2a","name":"subscription_started","occurredAt":1796457690086,` +
		`"userId":"42","path":"/checkout","properties":{"big":1152921504606847000,"coupon":null,` +
		`"plan":"team <b>&","price":9.5,"seats":3,"small":-3,"trial":false}}]}`
	if string(r.body) != want {
		t.Errorf("the body is\n%s\nwant\n%s", r.body, want)
	}
	if r.path != "/api/server-events" || r.query != "" {
		t.Errorf("sent to %s?%s", r.path, r.query)
	}
	if got := r.header.Get("Authorization"); got != "Bearer "+key {
		t.Errorf("Authorization is %q", got)
	}
	if got := r.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type is %q", got)
	}
	for name, values := range r.header {
		if name != "Authorization" && strings.Contains(strings.Join(values, " "), key[3:]) {
			t.Errorf("the header %s has the key", name)
		}
	}
	if strings.Contains(string(r.body), key[3:]) {
		t.Error("the body has the key")
	}
}

func TestTrackLeavesOutWhatIsNotGiven(t *testing.T) {
	in := newInstance(t, accepted)
	before := time.Now().UnixMilli()
	_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event(), event()}, in.options())
	after := time.Now().UnixMilli()
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(in.sent()[0].body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["v"] != 1.0 {
		t.Errorf("the batch has %v, want only v and events", body)
	}
	events := body["events"].([]any)
	uuid4 := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	ids := map[any]bool{}
	for _, e := range events {
		e := e.(map[string]any)
		if len(e) != 4 {
			t.Errorf("the event has %v, want only id, name, occurredAt, and userId", e)
		}
		id, _ := e["id"].(string)
		if !uuid4.MatchString(id) {
			t.Errorf("the ID %q is not a random UUID", id)
		}
		ids[id] = true
		occurredAt, _ := e["occurredAt"].(float64)
		if occurredAt < float64(before) || occurredAt > float64(after) || occurredAt != math.Trunc(occurredAt) {
			t.Errorf("occurredAt is %v, want now in milliseconds, from %d to %d", occurredAt, before, after)
		}
	}
	if len(ids) != 2 {
		t.Error("two events have the same ID")
	}
}

// JavaScript writes U+2028 in 3 bytes, and the instance counts 8 KB so.
func TestTrackPropertiesSize(t *testing.T) {
	properties := func(last string) map[string]any {
		p := map[string]any{}
		for i := range 16 {
			p[fmt.Sprintf("k%02d", i)] = strings.Repeat("x", 500)
		}
		p["k16"] = last
		return p
	}
	// 16 entries of 508 bytes, 16 commas, the braces, and 9 bytes of the last.
	exactly := properties(strings.Repeat("x", 38))
	withSeparators := properties(strings.Repeat(" ", 12) + "xx")
	tooLarge := properties(strings.Repeat("x", 39))

	in := newInstance(t, accepted)
	for _, p := range []map[string]any{exactly, withSeparators} {
		e := event()
		e.Properties = p
		if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{e}, in.options()); err != nil {
			t.Errorf("8,192 bytes are refused: %v", err)
		}
	}
	e := event()
	e.Properties = tooLarge
	_, err := ottertrail.Track(context.Background(), []ottertrail.Event{e}, in.options())
	if !errors.Is(err, ottertrail.ErrInvalidEvent) {
		t.Errorf("8,193 bytes: got %v, want ErrInvalidEvent", err)
	}
}

func TestTrackChecks(t *testing.T) {
	t.Setenv("OTTERTRAIL_HOST", "")
	t.Setenv("OTTERTRAIL_SECRET_KEY", "")
	in := newInstance(t, accepted)
	host := in.URL
	many := func(n int) map[string]any {
		p := map[string]any{}
		for i := range n {
			p[fmt.Sprintf("p%d", i)] = i
		}
		return p
	}
	withEvent := func(change func(*ottertrail.Event)) []ottertrail.Event {
		e := event()
		change(&e)
		return []ottertrail.Event{e}
	}
	name := func(n string) []ottertrail.Event { return withEvent(func(e *ottertrail.Event) { e.Name = n }) }
	userID := func(id string) []ottertrail.Event { return withEvent(func(e *ottertrail.Event) { e.UserID = id }) }
	properties := func(p map[string]any) []ottertrail.Event {
		return withEvent(func(e *ottertrail.Event) { e.Properties = p })
	}
	path := func(p string) []ottertrail.Event { return withEvent(func(e *ottertrail.Event) { e.Path = p }) }
	invalidKey := "sk_" + strings.Repeat("g", 64)

	tests := []struct {
		name   string
		events []ottertrail.Event
		opts   ottertrail.Options
		target error
		want   string
	}{
		{"no events", nil, ottertrail.Options{}, ottertrail.ErrInvalidEvent, "send 1 to 50 events at a time, not 0"},
		{"51 events", make([]ottertrail.Event, 51), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "not 51"},
		{"empty name", name(""), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "events[0]: the name must be 1 to 200 characters"},
		{"long name", name(strings.Repeat("\U0001F9A6", 201)), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the name must be"},
		{"name with a line break", name("a\nb"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the name must be"},
		{"name with NUL", name("a\x00b"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the name must be"},
		{"name not UTF-8", name("a\xffb"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the name must be"},
		{"empty user ID", userID(""), ottertrail.Options{}, ottertrail.ErrInvalidUserID, "events[0]: it must be 1 to 200 characters after trimming"},
		{"blank user ID", userID(" 　"), ottertrail.Options{}, ottertrail.ErrInvalidUserID, "1 to 200 characters"},
		{"long user ID", userID(strings.Repeat("\U0001F9A6", 100) + "a"), ottertrail.Options{}, ottertrail.ErrInvalidUserID, "1 to 200 characters"},
		{"user ID with a line break", userID("4\n2"), ottertrail.Options{}, ottertrail.ErrInvalidUserID, "control characters"},
		{"user ID not UTF-8", userID("42\xff"), ottertrail.Options{}, ottertrail.ErrInvalidUserID, "not valid UTF-8"},
		{"31 properties", properties(many(31)), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "it has 31 properties, and at most 30 are allowed"},
		{"empty property name", properties(map[string]any{"": 1}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "a property name must be 1 to 100 characters"},
		{"long property name", properties(map[string]any{strings.Repeat("\U0001F9A6", 51): 1}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "a property name must be"},
		{"property name not UTF-8", properties(map[string]any{"a\xff": 1}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "a property name must be"},
		{"long property text", properties(map[string]any{"a": strings.Repeat("\U0001F9A6", 250) + "a"}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, `the property "a" must be at most 500 characters`},
		{"property text with NUL", properties(map[string]any{"a": "\x00"}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "at most 500 characters"},
		{"NaN", properties(map[string]any{"a": math.NaN()}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, `the property "a" must be a finite number`},
		{"infinity", properties(map[string]any{"a": math.Inf(-1)}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "a finite number"},
		{"a list", properties(map[string]any{"a": []string{"b"}}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, `the property "a" must be a string, a number, a bool, or nil, not []string`},
		{"a map", properties(map[string]any{"a": map[string]any{"b": 1}}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "not map[string]interface {}"},
		{"a pointer", properties(map[string]any{"a": new(string)}), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "not *string"},
		{"path without /", path("checkout"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the path must start with one /"},
		{"path with //", path("//evil.example/x"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the path must"},
		{"long path", path("/" + strings.Repeat("a", 2048)), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the path must"},
		{"path with a tab", path("/a\tb"), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the path must"},
		{"before 1970", withEvent(func(e *ottertrail.Event) { e.OccurredAt = time.Unix(-1, 0) }), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "OccurredAt must not be before 1970"},
		{"bad ID", withEvent(func(e *ottertrail.Event) { e.ID = "not-a-uuid" }), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "the ID must be a UUID, or empty"},
		{"second event", append([]ottertrail.Event{event()}, name("pageview")...), ottertrail.Options{}, ottertrail.ErrInvalidEvent, `events[1]: the name "pageview" is the tracker's`},

		{"no host", []ottertrail.Event{event()}, ottertrail.Options{SecretKey: key}, ottertrail.ErrNoHost, "set OTTERTRAIL_HOST, or pass Options.Host"},
		{"ftp", []ottertrail.Event{event()}, ottertrail.Options{Host: "ftp://example.com", SecretKey: key}, ottertrail.ErrInvalidOptions, "Options.Host must start with https://"},
		{"http to another host", []ottertrail.Event{event()}, ottertrail.Options{Host: "http://example.com", SecretKey: key}, ottertrail.ErrInvalidOptions, "http:// only for localhost"},
		{"user and password", []ottertrail.Event{event()}, ottertrail.Options{Host: "https://a:b@example.com", SecretKey: key}, ottertrail.ErrInvalidOptions, "must not have a user name or a password"},
		{"a path", []ottertrail.Event{event()}, ottertrail.Options{Host: "https://example.com/api", SecretKey: key}, ottertrail.ErrInvalidOptions, "must have no path, query, or fragment"},
		{"a query", []ottertrail.Event{event()}, ottertrail.Options{Host: "https://example.com?", SecretKey: key}, ottertrail.ErrInvalidOptions, "must have no path"},
		{"a fragment", []ottertrail.Event{event()}, ottertrail.Options{Host: "https://example.com/#a", SecretKey: key}, ottertrail.ErrInvalidOptions, "must have no path"},
		{"not a URL", []ottertrail.Event{event()}, ottertrail.Options{Host: "example.com", SecretKey: key}, ottertrail.ErrInvalidOptions, "Options.Host is not a URL"},
		{"no key", []ottertrail.Event{event()}, ottertrail.Options{Host: host}, ottertrail.ErrNoSecretKey, "set OTTERTRAIL_SECRET_KEY, or pass Options.SecretKey"},
		{"bad key", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: invalidKey}, ottertrail.ErrInvalidSecretKey, "sk_ followed by 64 lower-case hex characters"},
		{"environment with a space", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Environment: "pro duction"}, ottertrail.ErrInvalidOptions, "Environment must be 1 to 64 letters"},
		{"environment starts with -", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Environment: "-prod"}, ottertrail.ErrInvalidOptions, "Environment must be"},
		{"long environment", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Environment: strings.Repeat("a", 65)}, ottertrail.ErrInvalidOptions, "Environment must be"},
		{"release with a space", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Release: "api 2"}, ottertrail.ErrInvalidOptions, "Release must be 1 to 200 characters"},
		{"release with U+3000", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Release: "api　2"}, ottertrail.ErrInvalidOptions, "Release must be"},
		{"release with a control", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Release: "api\x7f"}, ottertrail.ErrInvalidOptions, "Release must be"},
		{"long release", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Release: strings.Repeat("\U0001F9A6", 201)}, ottertrail.ErrInvalidOptions, "Release must be"},
		{"negative time-out", []ottertrail.Event{event()}, ottertrail.Options{Host: host, SecretKey: key, Timeout: -time.Second}, ottertrail.ErrInvalidOptions, "Timeout must not be negative"},
	}
	for _, name := range []string{"pageview", "engagement", "experiment", "error", "outbound_link", "file_download", "not_found", "vitals"} {
		tests = append(tests, struct {
			name   string
			events []ottertrail.Event
			opts   ottertrail.Options
			target error
			want   string
		}{"tracker's name " + name, withEvent(func(e *ottertrail.Event) { e.Name = name }), ottertrail.Options{}, ottertrail.ErrInvalidEvent, "is the tracker's"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ottertrail.Track(context.Background(), tt.events, tt.opts)
			if result != (ottertrail.Result{}) {
				t.Errorf("returned %+v", result)
			}
			if !errors.Is(err, tt.target) {
				t.Fatalf("the error %v does not wrap %v", err, tt.target)
			}
			if !strings.HasPrefix(err.Error(), "ottertrail: ") || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("the error is %q, want it to contain %q", err, tt.want)
			}
			var requestErr *ottertrail.Error
			if errors.As(err, &requestErr) {
				t.Errorf("a check returned an *Error")
			}
			checkNotShown(t, err, invalidKey)
		})
	}
	if n := len(in.sent()); n != 0 {
		t.Errorf("the checks sent %d requests", n)
	}
}

func TestTrackAccepts(t *testing.T) {
	t.Setenv("OTTERTRAIL_HOST", "")
	t.Setenv("OTTERTRAIL_SECRET_KEY", "")
	in := newInstance(t, accepted)
	thirty := map[string]any{}
	for i := range 30 {
		thirty[fmt.Sprintf("p%d", i)] = i
	}
	tests := []struct {
		name  string
		event ottertrail.Event
		opts  ottertrail.Options
	}{
		{"a name of 200 characters", ottertrail.Event{Name: strings.Repeat("\U0001F9A6", 200), UserID: "1"}, ottertrail.Options{}},
		{"a user ID of 200 characters", ottertrail.Event{Name: "a", UserID: strings.Repeat("\U0001F9A6", 100)}, ottertrail.Options{}},
		{"30 properties", ottertrail.Event{Name: "a", UserID: "1", Properties: thirty}, ottertrail.Options{}},
		{"long property names and text", ottertrail.Event{Name: "a", UserID: "1", Properties: map[string]any{
			strings.Repeat("\U0001F9A6", 50): strings.Repeat("\U0001F9A6", 250), "line": "a\nb",
		}}, ottertrail.Options{}},
		{"a path of 2,048 characters", ottertrail.Event{Name: "a", UserID: "1", Path: "/" + strings.Repeat("a", 2047)}, ottertrail.Options{}},
		{"a path with a query", ottertrail.Event{Name: "a", UserID: "1", Path: "/a?b=c#d"}, ottertrail.Options{}},
		{"an upper-case UUID", ottertrail.Event{Name: "a", UserID: "1", ID: "0B6E3C1A-5F3D-4C2B-9A8E-7D6F5E4C3B2A"}, ottertrail.Options{}},
		{"a long environment", event(), ottertrail.Options{Environment: "S" + strings.Repeat("._-9", 15) + "abc"}},
		{"a long release", event(), ottertrail.Options{Release: strings.Repeat("\U0001F9A6", 200)}},
		{"a host with a slash", event(), ottertrail.Options{Host: in.URL + "/"}},
		{"localhost", event(), ottertrail.Options{Host: strings.Replace(in.URL, "127.0.0.1", "LocalHost", 1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.opts.Host == "" {
				tt.opts.Host = in.URL
			}
			tt.opts.SecretKey = key
			if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{tt.event}, tt.opts); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestTrackEnvironmentVariables(t *testing.T) {
	in := newInstance(t, accepted)
	t.Run("are the defaults", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", in.URL)
		t.Setenv("OTTERTRAIL_SECRET_KEY", key)
		if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, ottertrail.Options{}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("options win over them", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", "ftp://nowhere")
		t.Setenv("OTTERTRAIL_SECRET_KEY", "sk_bad")
		if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a bad host is named by its variable", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", "http://example.com")
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, ottertrail.Options{SecretKey: key})
		if !errors.Is(err, ottertrail.ErrInvalidOptions) || !strings.Contains(err.Error(), "OTTERTRAIL_HOST must start") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("not set", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", "")
		if err := os.Unsetenv("OTTERTRAIL_HOST"); err != nil {
			t.Fatal(err)
		}
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, ottertrail.Options{SecretKey: key})
		if !errors.Is(err, ottertrail.ErrNoHost) {
			t.Errorf("got %v, want ErrNoHost", err)
		}
	})
	if n := len(in.sent()); n != 2 {
		t.Errorf("got %d requests, want 2", n)
	}
}

func checkRequestError(t *testing.T, err error, status int, code, message string) *ottertrail.Error {
	t.Helper()
	var requestErr *ottertrail.Error
	if !errors.As(err, &requestErr) {
		t.Fatalf("the error %v is not an *ottertrail.Error", err)
	}
	if requestErr.StatusCode != status || requestErr.Code != code || requestErr.Message != message {
		t.Errorf("got %d %q %q, want %d %q %q", requestErr.StatusCode, requestErr.Code, requestErr.Message, status, code, message)
	}
	checkNotShown(t, err, key)
	return requestErr
}

func TestTrackRefused(t *testing.T) {
	tests := []struct {
		answer        answer
		code, message string
		text          string
	}{
		{answer{status: 400, body: `{"error":"bad_event","message":"An event has properties that it cannot have."}`},
			"bad_event", "An event has properties that it cannot have.",
			"ottertrail: the instance answered 400 bad_event: An event has properties that it cannot have."},
		{answer{status: 401, body: `{"error":"unknown_key","message":"No project has this key."}`},
			"unknown_key", "No project has this key.", "ottertrail: the instance answered 401 unknown_key: No project has this key."},
		{answer{status: 403, body: `{"error":"refused","message":"The events cannot be saved."}`},
			"refused", "The events cannot be saved.", "ottertrail: the instance answered 403 refused: The events cannot be saved."},
		{answer{status: 413, body: `{"error":"too_large"}`}, "too_large", "", "ottertrail: the instance answered 413 too_large"},
		// A version from before server-side events, or a proxy.
		{answer{status: 404, body: `Not found`}, "", "", "ottertrail: the instance answered 404 Not Found"},
		{answer{status: 502, body: `<html>Bad gateway</html>`}, "", "", "ottertrail: the instance answered 502 Bad Gateway"},
		// A redirect is not followed: it would send the key to another address.
		{answer{status: 307, body: ``}, "", "", "ottertrail: the instance answered 307 Temporary Redirect"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.answer.status), func(t *testing.T) {
			in := newInstance(t, tt.answer, accepted)
			result, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options())
			if result != (ottertrail.Result{}) {
				t.Errorf("returned %+v", result)
			}
			checkRequestError(t, err, tt.answer.status, tt.code, tt.message)
			if err.Error() != tt.text {
				t.Errorf("the error is %q, want %q", err, tt.text)
			}
			if n := len(in.sent()); n != 1 {
				t.Errorf("sent %d requests, want 1", n)
			}
		})
	}

	t.Run("202 that is not the counts", func(t *testing.T) {
		in := newInstance(t, answer{status: 202, body: `ok`})
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 202, "", "the answer is not the counts of the events")
	})
}

func TestTrackRetries(t *testing.T) {
	shortWaits(t)
	unavailable := answer{status: 503, retryAfter: "5", body: `{"error":"unavailable","message":"The events could not be saved. Send them again."}`}
	tooMany := answer{status: 429, body: `{"error":"too_many","message":"Too many events."}`}

	t.Run("after Retry-After, with the same body", func(t *testing.T) {
		in := newInstance(t, unavailable, unavailable, answer{status: 202, body: `{"stored":2,"tooOld":0,"ignored":0}`})
		result, err := ottertrail.Track(context.Background(), []ottertrail.Event{event(), event()}, in.options())
		if err != nil {
			t.Fatal(err)
		}
		if result.Stored != 2 {
			t.Errorf("got %+v", result)
		}
		requests := in.sent()
		if len(requests) != 3 {
			t.Fatalf("got %d requests, want 3", len(requests))
		}
		for i := 1; i < 3; i++ {
			if string(requests[i].body) != string(requests[0].body) {
				t.Errorf("attempt %d sent another body:\n%s\n%s", i+1, requests[i].body, requests[0].body)
			}
			if gap := requests[i].at.Sub(requests[i-1].at); gap < 50*time.Millisecond {
				t.Errorf("attempt %d came %v after the one before, want 5 units of 10 ms", i+1, gap)
			}
		}
	})

	t.Run("1 and then 2 units without Retry-After", func(t *testing.T) {
		in := newInstance(t, tooMany)
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 429, "too_many", "Too many events.")
		requests := in.sent()
		if len(requests) != 3 {
			t.Fatalf("got %d requests, want 3", len(requests))
		}
		if gap := requests[1].at.Sub(requests[0].at); gap < 10*time.Millisecond {
			t.Errorf("the first wait was %v, want 10 ms", gap)
		}
		if gap := requests[2].at.Sub(requests[1].at); gap < 20*time.Millisecond {
			t.Errorf("the second wait was %v, want 20 ms", gap)
		}
	})

	t.Run("Retry-After is at most 30 seconds", func(t *testing.T) {
		in := newInstance(t, answer{status: 503, retryAfter: "3600"}, accepted)
		start := time.Now()
		if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options()); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took < 300*time.Millisecond || took > 3*time.Second {
			t.Errorf("took %v, want 30 units of 10 ms", took)
		}
	})

	t.Run("the last failure is the error", func(t *testing.T) {
		in := newInstance(t, unavailable)
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 503, "unavailable", "The events could not be saved. Send them again.")
		if n := len(in.sent()); n != 3 {
			t.Errorf("got %d requests, want 3", n)
		}
	})

	t.Run("after a network error", func(t *testing.T) {
		in := newInstance(t, accepted)
		in.Close()
		start := time.Now()
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, in.options())
		requestErr := checkRequestError(t, err, 0, "", "")
		if requestErr.Err == nil || !strings.HasPrefix(err.Error(), "ottertrail: the events could not be sent: ") {
			t.Errorf("the error is %q", err)
		}
		if took := time.Since(start); took < 30*time.Millisecond {
			t.Errorf("took %v, want 1 and 2 units of 10 ms between 3 attempts", took)
		}
	})
}

func TestTrackTimeout(t *testing.T) {
	shortWaits(t)
	t.Run("each attempt", func(t *testing.T) {
		in := newInstance(t, answer{hang: true})
		opts := in.options()
		opts.Timeout = 50 * time.Millisecond
		start := time.Now()
		_, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, opts)
		checkRequestError(t, err, 0, "", "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the error %v does not wrap context.DeadlineExceeded", err)
		}
		if n := len(in.sent()); n != 3 {
			t.Errorf("got %d requests, want 3", n)
		}
		if took := time.Since(start); took < 180*time.Millisecond || took > 5*time.Second {
			t.Errorf("took %v, want 3 time-outs of 50 ms and waits of 30 ms", took)
		}
	})

	t.Run("then an answer", func(t *testing.T) {
		in := newInstance(t, answer{hang: true}, accepted)
		opts := in.options()
		opts.Timeout = 50 * time.Millisecond
		if _, err := ottertrail.Track(context.Background(), []ottertrail.Event{event()}, opts); err != nil {
			t.Fatal(err)
		}
		requests := in.sent()
		if len(requests) != 2 || string(requests[0].body) != string(requests[1].body) {
			t.Errorf("got %d requests, want 2 with the same body", len(requests))
		}
	})
}

func TestTrackContext(t *testing.T) {
	t.Run("ended before", func(t *testing.T) {
		in := newInstance(t, accepted)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := ottertrail.Track(ctx, []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 0, "", "")
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the error %v does not wrap context.Canceled", err)
		}
		if n := len(in.sent()); n != 0 {
			t.Errorf("got %d requests, want 0", n)
		}
	})

	t.Run("ends during a wait", func(t *testing.T) {
		// Real seconds: the context ends long before Retry-After.
		in := newInstance(t, answer{status: 503, retryAfter: "30"})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := ottertrail.Track(ctx, []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 0, "", "")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the error %v does not wrap context.DeadlineExceeded", err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("took %v", took)
		}
		if n := len(in.sent()); n != 1 {
			t.Errorf("got %d requests, want 1", n)
		}
	})

	t.Run("ends during a request", func(t *testing.T) {
		in := newInstance(t, answer{hang: true})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_, err := ottertrail.Track(ctx, []ottertrail.Event{event()}, in.options())
		checkRequestError(t, err, 0, "", "")
		if n := len(in.sent()); n != 1 {
			t.Errorf("got %d requests, want 1: no retry after the context ends", n)
		}
	})
}
