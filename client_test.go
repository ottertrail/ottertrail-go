package ottertrail_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ottertrail/ottertrail-go"
)

var apiKey = "otk_" + strings.Repeat("fedcba9876543210", 4)

var projects = answer{status: 200, body: `{"projects":[{"id":"p1","name":"Shop","added":"a field of a later version"}],"more":{"a":[1]}}`}

func newClient(t *testing.T, host string) *ottertrail.Client {
	t.Helper()
	client, err := ottertrail.NewClient(ottertrail.ClientOptions{Host: host, APIKey: apiKey})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func checkAPIError(t *testing.T, err error, status int, code, message string) {
	t.Helper()
	var apiErr *ottertrail.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("the error %v is not an *ottertrail.APIError", err)
	}
	if apiErr.StatusCode != status || apiErr.Code != code || apiErr.Message != message {
		t.Errorf("got %d %q %q, want %d %q %q", apiErr.StatusCode, apiErr.Code, apiErr.Message, status, code, message)
	}
	checkNotShown(t, err, apiKey)
}

func checkNetworkError(t *testing.T, err error) *ottertrail.NetworkError {
	t.Helper()
	var networkErr *ottertrail.NetworkError
	if !errors.As(err, &networkErr) || networkErr.Err == nil {
		t.Fatalf("the error %v is not an *ottertrail.NetworkError with a cause", err)
	}
	if !strings.HasPrefix(err.Error(), "ottertrail: the request could not be sent: ") {
		t.Errorf("the error is %q", err)
	}
	var apiErr *ottertrail.APIError
	if errors.As(err, &apiErr) {
		t.Error("a network error is also an *APIError")
	}
	checkNotShown(t, err, apiKey)
	return networkErr
}

func TestClientSendsAGet(t *testing.T) {
	in := newInstance(t, projects)
	client := newClient(t, in.URL)
	answer, err := client.WebAnalytics(context.Background(), "p 1", url.Values{"period": {"30d"}, "country": {"MY", "SG"}})
	if err != nil {
		t.Fatal(err)
	}
	r := in.sent()[0]
	if r.method != "GET" || r.rawPath != "/api/v1/projects/p%201/report" || r.query != "country=MY&country=SG&period=30d" {
		t.Errorf("sent %s %s?%s", r.method, r.rawPath, r.query)
	}
	if got := r.header.Get("Authorization"); got != "Bearer "+apiKey {
		t.Errorf("Authorization is %q", got)
	}
	if got := r.header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept is %q", got)
	}
	if got := r.header.Get("Content-Type"); got != "" || len(r.body) != 0 {
		t.Errorf("a GET has the Content-Type %q and the body %q", got, r.body)
	}
	if string(answer) != projects.body {
		t.Errorf("returned %s", answer)
	}

	// Fields that the caller's type does not have are ignored.
	var list struct {
		Projects []struct{ ID, Name string }
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Projects) != 1 || list.Projects[0].ID != "p1" || list.Projects[0].Name != "Shop" {
		t.Errorf("decoded %+v", list)
	}

	if _, err := client.ListProjects(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if r := in.sent()[1]; r.rawPath != "/api/v1/projects" || r.query != "" {
		t.Errorf("sent %s?%s", r.rawPath, r.query)
	}
}

func TestClientSendsABody(t *testing.T) {
	in := newInstance(t, answer{status: 201, body: `{"id":"g1"}`})
	client := newClient(t, in.URL)
	type step struct {
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	answer, err := client.CreateGoal(context.Background(), "p1", map[string]any{"name": "Buy <now> & pay", "step": step{"page", "/checkout"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(answer) != `{"id":"g1"}` {
		t.Errorf("returned %s", answer)
	}
	if _, err := client.EndExperiment(context.Background(), "p1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.UpdateCheck(context.Background(), "p1", "c1", json.RawMessage(`{"paused":false}`)); err != nil {
		t.Fatal(err)
	}
	requests := in.sent()
	want := []struct{ method, path, body string }{
		{"POST", "/api/v1/projects/p1/goals", `{"name":"Buy <now> & pay","step":{"kind":"page","path":"/checkout"}}`},
		{"POST", "/api/v1/projects/p1/experiments/end", `{}`},
		{"PATCH", "/api/v1/projects/p1/checks/c1", `{"paused":false}`},
	}
	for i, w := range want {
		r := requests[i]
		if r.method != w.method || r.rawPath != w.path || string(r.body) != w.body || r.query != "" {
			t.Errorf("sent %s %s?%s %s, want %s %s %s", r.method, r.rawPath, r.query, r.body, w.method, w.path, w.body)
		}
		if got := r.header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type is %q", got)
		}
	}
}

func TestClientChecksArguments(t *testing.T) {
	in := newInstance(t, projects)
	client := newClient(t, in.URL)
	for _, id := range []string{"", ".", ".."} {
		_, err := client.ListGoals(context.Background(), id, nil)
		if !errors.Is(err, ottertrail.ErrInvalidArgument) || !strings.Contains(err.Error(), "projectId must not be empty") {
			t.Errorf("the project ID %q: got %v", id, err)
		}
	}
	_, err := client.Trace(context.Background(), "p1", "", nil)
	if !errors.Is(err, ottertrail.ErrInvalidArgument) || !strings.Contains(err.Error(), "traceId") {
		t.Errorf("got %v", err)
	}
	_, err = client.CreateProject(context.Background(), map[string]any{"name": make(chan int)})
	if !errors.Is(err, ottertrail.ErrInvalidArgument) || !strings.Contains(err.Error(), "the body cannot be sent as JSON") {
		t.Errorf("got %v", err)
	}
	if n := len(in.sent()); n != 0 {
		t.Errorf("the checks sent %d requests", n)
	}
}

func TestNewClient(t *testing.T) {
	t.Setenv("OTTERTRAIL_HOST", "")
	t.Setenv("OTTERTRAIL_API_KEY", "")
	host := "https://name.ottertrail.app"
	tests := []struct {
		name   string
		opts   ottertrail.ClientOptions
		target error
		want   string
	}{
		{"no host", ottertrail.ClientOptions{APIKey: apiKey}, ottertrail.ErrNoHost, "set OTTERTRAIL_HOST, or pass ClientOptions.Host"},
		{"http to another host", ottertrail.ClientOptions{Host: "http://example.com", APIKey: apiKey}, ottertrail.ErrInvalidOptions, "ClientOptions.Host must start with https://"},
		{"a path", ottertrail.ClientOptions{Host: host + "/api/v1", APIKey: apiKey}, ottertrail.ErrInvalidOptions, "must have no path"},
		{"no key", ottertrail.ClientOptions{Host: host}, ottertrail.ErrNoAPIKey, "set OTTERTRAIL_API_KEY, or pass ClientOptions.APIKey"},
		{"a secret key", ottertrail.ClientOptions{Host: host, APIKey: key}, ottertrail.ErrInvalidAPIKey, "otk_ followed by 64 lower-case hex characters"},
		{"upper case", ottertrail.ClientOptions{Host: host, APIKey: strings.ToUpper(apiKey[:20]) + apiKey[20:]}, ottertrail.ErrInvalidAPIKey, "otk_ followed by"},
		{"upper-case hex", ottertrail.ClientOptions{Host: host, APIKey: "otk_" + strings.ToUpper(apiKey[4:])}, ottertrail.ErrInvalidAPIKey, "otk_ followed by"},
		{"63 characters", ottertrail.ClientOptions{Host: host, APIKey: apiKey[:67]}, ottertrail.ErrInvalidAPIKey, "otk_ followed by"},
		{"a line break", ottertrail.ClientOptions{Host: host, APIKey: apiKey + "\n"}, ottertrail.ErrInvalidAPIKey, "otk_ followed by"},
		{"negative time-out", ottertrail.ClientOptions{Host: host, APIKey: apiKey, Timeout: -time.Second}, ottertrail.ErrInvalidOptions, "Timeout must not be negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := ottertrail.NewClient(tt.opts)
			if client != nil {
				t.Error("returned a client")
			}
			if !errors.Is(err, tt.target) {
				t.Fatalf("the error %v does not wrap %v", err, tt.target)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("the error is %q, want it to contain %q", err, tt.want)
			}
			checkNotShown(t, err, apiKey)
			checkNotShown(t, err, tt.opts.APIKey)
		})
	}
}

func TestClientEnvironmentVariables(t *testing.T) {
	in := newInstance(t, projects)
	t.Run("are the defaults", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", in.URL)
		t.Setenv("OTTERTRAIL_API_KEY", apiKey)
		client, err := ottertrail.NewClient(ottertrail.ClientOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.ListProjects(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if got := in.sent()[0].header.Get("Authorization"); got != "Bearer "+apiKey {
			t.Errorf("Authorization is %q", got)
		}
	})
	t.Run("options win over them", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", "ftp://nowhere")
		t.Setenv("OTTERTRAIL_API_KEY", "otk_bad")
		if _, err := newClient(t, in.URL).ListProjects(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a bad host is named by its variable", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_HOST", "http://example.com")
		_, err := ottertrail.NewClient(ottertrail.ClientOptions{APIKey: apiKey})
		if !errors.Is(err, ottertrail.ErrInvalidOptions) || !strings.Contains(err.Error(), "OTTERTRAIL_HOST must start") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("not set", func(t *testing.T) {
		t.Setenv("OTTERTRAIL_API_KEY", "")
		if err := os.Unsetenv("OTTERTRAIL_API_KEY"); err != nil {
			t.Fatal(err)
		}
		_, err := ottertrail.NewClient(ottertrail.ClientOptions{Host: in.URL})
		if !errors.Is(err, ottertrail.ErrNoAPIKey) {
			t.Errorf("got %v, want ErrNoAPIKey", err)
		}
	})
}

// The key is not in the output of fmt, in any form.
func TestClientHidesTheKey(t *testing.T) {
	client := newClient(t, "https://name.ottertrail.app")
	type holder struct {
		Exported *ottertrail.Client
		hidden   ottertrail.Client
		pointer  *ottertrail.Client
	}
	values := []any{client, *client, holder{client, *client, client}, &holder{client, *client, client}}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, value := range values {
			text := fmt.Sprintf(format, value)
			if strings.Contains(text, apiKey[4:20]) || strings.Contains(text, fmt.Sprintf("%x", apiKey[4:20])) {
				t.Errorf("%s shows the key: %s", format, text)
			}
		}
	}
	if got := fmt.Sprint(client); got != "ottertrail.Client{Host: https://name.ottertrail.app}" {
		t.Errorf("fmt.Sprint(client) = %q", got)
	}
}

func TestClientRefused(t *testing.T) {
	tests := []struct {
		answer        answer
		code, message string
		text          string
	}{
		{answer{status: 400, body: `{"error":"bad_request","message":"querystring/period must be equal to one of the allowed values"}`},
			"bad_request", "querystring/period must be equal to one of the allowed values",
			"ottertrail: the instance answered 400 bad_request: querystring/period must be equal to one of the allowed values"},
		{answer{status: 401, body: `{"error":"invalid_key","message":"The key is not valid."}`},
			"invalid_key", "The key is not valid.", "ottertrail: the instance answered 401 invalid_key: The key is not valid."},
		{answer{status: 403, body: `{"error":"read_only","message":"This key reads only.","extra":1}`},
			"read_only", "This key reads only.", "ottertrail: the instance answered 403 read_only: This key reads only."},
		{answer{status: 404, body: `{"error":"not_found"}`}, "not_found", "", "ottertrail: the instance answered 404 not_found"},
		// An answer from a proxy.
		{answer{status: 500, body: `<html>Error</html>`}, "", "", "ottertrail: the instance answered 500 Internal Server Error"},
		// A redirect is not followed: it would send the key to another address.
		{answer{status: 307}, "", "", "ottertrail: the instance answered 307 Temporary Redirect"},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.answer.status), func(t *testing.T) {
			in := newInstance(t, tt.answer, projects)
			answer, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
			if answer != nil {
				t.Errorf("returned %s", answer)
			}
			checkAPIError(t, err, tt.answer.status, tt.code, tt.message)
			if err.Error() != tt.text {
				t.Errorf("the error is %q, want %q", err, tt.text)
			}
			if n := len(in.sent()); n != 1 {
				t.Errorf("sent %d requests, want 1", n)
			}
		})
	}

	t.Run("307 to the instance's own domain", func(t *testing.T) {
		in := newInstance(t, projects)
		redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, in.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}))
		t.Cleanup(redirecting.Close)
		_, err := newClient(t, redirecting.URL).ListProjects(context.Background(), nil)
		checkAPIError(t, err, 307, "", "the instance moved to "+in.URL+"/api/v1/projects. Use that address as the host")
		if n := len(in.sent()); n != 0 {
			t.Errorf("followed the redirect")
		}
	})

	t.Run("200 that is not JSON", func(t *testing.T) {
		in := newInstance(t, answer{status: 200, body: `<html>Sign in</html>`})
		_, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
		checkAPIError(t, err, 200, "", "the answer is not JSON")
	})
}

func TestClientRetries(t *testing.T) {
	shortWaits(t)
	unavailable := answer{status: 503, retryAfter: "5", body: `{"error":"unavailable","message":"The database does not answer."}`}
	tooMany := answer{status: 429, retryAfter: "2", body: `{"error":"too_many_requests","message":"Too many requests."}`}

	t.Run("a GET after Retry-After", func(t *testing.T) {
		in := newInstance(t, unavailable, unavailable, projects)
		answer, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
		if err != nil || string(answer) != projects.body {
			t.Fatalf("returned %s, %v", answer, err)
		}
		requests := in.sent()
		if len(requests) != 3 {
			t.Fatalf("got %d requests, want 3", len(requests))
		}
		for i := 1; i < 3; i++ {
			if gap := requests[i].at.Sub(requests[i-1].at); gap < 50*time.Millisecond {
				t.Errorf("attempt %d came %v after the one before, want 5 units of 10 ms", i+1, gap)
			}
		}
	})

	for _, status := range []int{429, 502, 503, 504} {
		t.Run(fmt.Sprintf("GET, PUT, and PATCH after %d", status), func(t *testing.T) {
			in := newInstance(t, answer{status: status})
			client := newClient(t, in.URL)
			_, getErr := client.ListProjects(context.Background(), nil)
			_, putErr := client.UpdateGoal(context.Background(), "p1", "g1", nil)
			_, patchErr := client.RenameProject(context.Background(), "p1", nil)
			for _, err := range []error{getErr, putErr, patchErr} {
				checkAPIError(t, err, status, "", "")
			}
			if n := len(in.sent()); n != 9 {
				t.Errorf("got %d requests, want 3 for each", n)
			}
		})
	}

	t.Run("1 and then 2 units without Retry-After", func(t *testing.T) {
		in := newInstance(t, answer{status: 502})
		_, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
		checkAPIError(t, err, 502, "", "")
		requests := in.sent()
		if gap := requests[1].at.Sub(requests[0].at); gap < 10*time.Millisecond {
			t.Errorf("the first wait was %v, want 10 ms", gap)
		}
		if gap := requests[2].at.Sub(requests[1].at); gap < 20*time.Millisecond {
			t.Errorf("the second wait was %v, want 20 ms", gap)
		}
	})

	t.Run("Retry-After is at most 30 seconds", func(t *testing.T) {
		in := newInstance(t, answer{status: 429, retryAfter: "3600"}, projects)
		start := time.Now()
		if _, err := newClient(t, in.URL).ListProjects(context.Background(), nil); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took < 300*time.Millisecond || took > 3*time.Second {
			t.Errorf("took %v, want 30 units of 10 ms", took)
		}
	})

	t.Run("a POST after 429, with the same body", func(t *testing.T) {
		in := newInstance(t, tooMany, answer{status: 201, body: `{"id":"g1"}`})
		_, err := newClient(t, in.URL).CreateGoal(context.Background(), "p1", map[string]string{"name": "Signed up"})
		if err != nil {
			t.Fatal(err)
		}
		requests := in.sent()
		if len(requests) != 2 || string(requests[0].body) != string(requests[1].body) {
			t.Errorf("got %d requests, want 2 with the same body", len(requests))
		}
	})

	for _, status := range []int{500, 502, 503, 504} {
		t.Run(fmt.Sprintf("a POST not after %d", status), func(t *testing.T) {
			in := newInstance(t, answer{status: status}, projects)
			_, err := newClient(t, in.URL).CreateGoal(context.Background(), "p1", nil)
			checkAPIError(t, err, status, "", "")
			if n := len(in.sent()); n != 1 {
				t.Errorf("got %d requests, want 1", n)
			}
		})
	}

	t.Run("not after 400", func(t *testing.T) {
		in := newInstance(t, answer{status: 400, body: `{"error":"bad_request","message":"No."}`}, projects)
		_, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
		checkAPIError(t, err, 400, "bad_request", "No.")
		if n := len(in.sent()); n != 1 {
			t.Errorf("got %d requests, want 1", n)
		}
	})

	t.Run("a GET after a network error", func(t *testing.T) {
		in := newInstance(t, projects)
		in.Close()
		start := time.Now()
		_, err := newClient(t, in.URL).ListProjects(context.Background(), nil)
		checkNetworkError(t, err)
		if took := time.Since(start); took < 30*time.Millisecond {
			t.Errorf("took %v, want 1 and 2 units of 10 ms between 3 attempts", took)
		}
	})

	t.Run("a POST not after a network error", func(t *testing.T) {
		in := newInstance(t, projects)
		in.Close()
		start := time.Now()
		_, err := newClient(t, in.URL).CreateGoal(context.Background(), "p1", nil)
		checkNetworkError(t, err)
		if took := time.Since(start); took >= 10*time.Millisecond {
			t.Errorf("took %v: it waited to try again", took)
		}
	})
}

func TestClientTimeout(t *testing.T) {
	shortWaits(t)
	options := func(host string) ottertrail.ClientOptions {
		return ottertrail.ClientOptions{Host: host, APIKey: apiKey, Timeout: 50 * time.Millisecond}
	}

	t.Run("each attempt of a GET", func(t *testing.T) {
		in := newInstance(t, answer{hang: true})
		client, err := ottertrail.NewClient(options(in.URL))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = client.ListProjects(context.Background(), nil)
		checkNetworkError(t, err)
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

	t.Run("a POST once", func(t *testing.T) {
		in := newInstance(t, answer{hang: true})
		client, err := ottertrail.NewClient(options(in.URL))
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.CreateGoal(context.Background(), "p1", nil)
		checkNetworkError(t, err)
		if n := len(in.sent()); n != 1 {
			t.Errorf("got %d requests, want 1", n)
		}
	})

	t.Run("10 seconds by default", func(t *testing.T) {
		in := newInstance(t, answer{hang: true})
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_, err := newClient(t, in.URL).ListProjects(ctx, nil)
		checkNetworkError(t, err)
		if n := len(in.sent()); n != 1 {
			t.Errorf("got %d requests, want 1: the first attempt is still waiting when the context ends", n)
		}
	})
}

func TestClientContext(t *testing.T) {
	t.Run("ended before", func(t *testing.T) {
		in := newInstance(t, projects)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := newClient(t, in.URL).ListProjects(ctx, nil)
		checkNetworkError(t, err)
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
		_, err := newClient(t, in.URL).ListProjects(ctx, nil)
		checkNetworkError(t, err)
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
}
