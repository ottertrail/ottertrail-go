package ottertrail

//go:generate go run ./internal/apigen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	apiKeyVariable = "OTTERTRAIL_API_KEY"
	apiKeyPrefix   = "otk_"
	// A report or a trace can be large, but an answer above this is not one.
	maxAPIAnswer = 32 << 20
)

// The errors of [NewClient] and of the [Client]'s methods about their
// arguments wrap one of these, or [ErrNoHost] or [ErrInvalidOptions]. Test them
// with [errors.Is]. No error contains the API key.
var (
	// ErrNoAPIKey means that both ClientOptions.APIKey and OTTERTRAIL_API_KEY
	// are empty.
	ErrNoAPIKey = errors.New("ottertrail: no API key")

	// ErrInvalidAPIKey means that the API key is not otk_ followed by 64
	// lower-case hex characters.
	ErrInvalidAPIKey = errors.New("ottertrail: the API key is not valid")

	// ErrInvalidArgument means that a path argument, such as a project's ID, is
	// empty, "." or "..", or that the body cannot be sent as JSON.
	ErrInvalidArgument = errors.New("ottertrail: an argument is not valid")
)

// ClientOptions are the options of [NewClient]. Every field is optional.
type ClientOptions struct {
	// Host is the address where the instance's dashboard opens, such as
	// https://name.ottertrail.app. Empty means the environment variable
	// OTTERTRAIL_HOST. It must be https, or http for localhost, 127.0.0.1, or
	// [::1], with no path, query, or fragment.
	Host string

	// APIKey is a person's API key, otk_ followed by 64 lower-case hex
	// characters. Empty means the environment variable OTTERTRAIL_API_KEY.
	APIKey string

	// Timeout is the limit of each attempt. Zero means 10 seconds.
	Timeout time.Duration
}

// Client calls the API of one Ottertrail instance, at /api/v1, with a
// person's API key. Create it with [NewClient]. It is safe for concurrent use.
//
// Each method is one operation of the API, named from its operationId. Path
// arguments come in the path's order. A GET method takes the query as
// [url.Values], which can be nil. Another method takes the body as a value that
// [encoding/json] marshals, such as a map or a struct. A nil body is sent as {}.
//
// A method returns the answer's JSON as it came. Decode it with
// [json.Unmarshal] into a type of your own. A new version of the instance can
// add fields to an answer, and json.Unmarshal ignores fields that your type
// does not have.
//
// When the instance refuses the request, the error is an [*APIError]. When no
// answer came, the error is a [*NetworkError].
//
// A method tries at most 3 times. GET, PUT, and PATCH try again after a
// network error, a time-out, or an answer of 429, 502, 503, or 504. POST tries
// again only after 429, because the instance refused it before any change. It
// waits as long as the answer's Retry-After says, at most 30 seconds, or else 1
// second and then 2 seconds. A method stops when its context ends.
type Client struct {
	origin  string
	timeout time.Duration
	// A pointer, so that fmt prints an address in place of the key, even for
	// a Client in a field of another struct.
	key *string
}

// NewClient returns a client of the instance at opts.Host with the API key
// opts.APIKey, or with OTTERTRAIL_HOST and OTTERTRAIL_API_KEY. It checks both
// before any request. Such an error wraps [ErrNoHost], [ErrInvalidOptions],
// [ErrNoAPIKey], or [ErrInvalidAPIKey].
func NewClient(opts ClientOptions) (*Client, error) {
	origin, err := instanceOrigin(opts.Host, "ClientOptions.Host")
	if err != nil {
		return nil, err
	}
	key := opts.APIKey
	if key == "" {
		key = os.Getenv(apiKeyVariable)
	}
	if key == "" {
		return nil, fmt.Errorf("%w: set %s, or pass ClientOptions.APIKey. Create a key on API keys, in the account's menu", ErrNoAPIKey, apiKeyVariable)
	}
	if !isAPIKey(key) {
		// The message never includes the key: it is a secret.
		return nil, fmt.Errorf("%w: use an API key, otk_ followed by 64 lower-case hex characters", ErrInvalidAPIKey)
	}
	timeout := opts.Timeout
	if timeout < 0 {
		return nil, fmt.Errorf("%w: Timeout must not be negative", ErrInvalidOptions)
	}
	if timeout == 0 {
		timeout = defaultTimeout
	}
	return &Client{origin: origin, timeout: timeout, key: &key}, nil
}

// String returns the client's host, without the API key.
func (c Client) String() string { return "ottertrail.Client{Host: " + c.origin + "}" }

// GoString returns the client's host, without the API key.
func (c Client) GoString() string { return c.String() }

// isAPIKey reports whether key matches ^otk_[0-9a-f]{64}$.
func isAPIKey(key string) bool {
	hexPart, found := strings.CutPrefix(key, apiKeyPrefix)
	return found && isLowerHex(hexPart, 64)
}

// APIError is the error of a [Client]'s method when the instance refused the
// request.
type APIError struct {
	// StatusCode is the HTTP status of the answer, such as 400 or 404.
	StatusCode int

	// Code is the instance's error code, such as "bad_request", "invalid_key",
	// or "read_only". It is empty when the answer had none, for example an
	// answer from a proxy.
	Code string

	// Message is the instance's message, in English. It says what to correct.
	// It can be empty.
	Message string
}

func (e *APIError) Error() string {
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

// NetworkError is the error of a [Client]'s method when no answer came: a
// network error, the end of an attempt's time-out, or the end of the context.
type NetworkError struct {
	// Err is the cause. It wraps [context.DeadlineExceeded] after a time-out,
	// and [context.Canceled] when the context was canceled.
	Err error
}

func (e *NetworkError) Error() string {
	return "ottertrail: the request could not be sent: " + e.Err.Error()
}

func (e *NetworkError) Unwrap() error { return e.Err }

// call sends one operation. template is the operation's path, whose
// placeholders take the arguments in order.
func (c *Client) call(ctx context.Context, method, template string, arguments []string, query url.Values, body any) (json.RawMessage, error) {
	path, err := fillPath(template, arguments)
	if err != nil {
		return nil, err
	}
	target := c.origin + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var payload []byte
	if method != http.MethodGet {
		if body == nil {
			body = struct{}{}
		}
		if payload, err = encode(body); err != nil {
			return nil, fmt.Errorf("%w: the body cannot be sent as JSON: %v", ErrInvalidArgument, err)
		}
	}
	for attempt := 1; ; attempt++ {
		answer, retryAfter, err := c.send(ctx, method, target, payload)
		if err == nil {
			return answer, nil
		}
		if !retried(method, err) || attempt == attempts || ctx.Err() != nil {
			return nil, err
		}
		if err := pause(ctx, attempt, retryAfter); err != nil {
			return nil, &NetworkError{Err: err}
		}
	}
}

// retried reports whether an attempt that failed with err is sent again. A
// POST is sent again only after 429, as the instance changed nothing then.
func retried(method string, err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return method != http.MethodPost
	}
	switch apiErr.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return method != http.MethodPost
	}
	return false
}

// send sends the request once. retryAfter is the answer's Retry-After in
// seconds, or -1 without one.
func (c *Client) send(ctx context.Context, method, target string, payload []byte) (answer json.RawMessage, retryAfter int, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, -1, &NetworkError{Err: err}
	}
	request.Header.Set("Authorization", "Bearer "+*c.key)
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, -1, &NetworkError{Err: err}
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, maxAPIAnswer+1))
	if err != nil {
		return nil, -1, &NetworkError{Err: err}
	}
	if len(content) > maxAPIAnswer {
		return nil, -1, &APIError{StatusCode: response.StatusCode, Message: fmt.Sprintf("the answer is larger than %d MiB", maxAPIAnswer>>20)}
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		if !json.Valid(content) {
			return nil, -1, &APIError{StatusCode: response.StatusCode, Message: "the answer is not JSON"}
		}
		return content, -1, nil
	}
	var refusal struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	// An answer from a proxy can be anything: then it has no code.
	_ = json.Unmarshal(content, &refusal)
	apiErr := &APIError{StatusCode: response.StatusCode, Code: refusal.Error, Message: refusal.Message}
	// The instance answers 307 to its own domain. A redirect is not followed:
	// Go would drop the key on the way to another host.
	if location := response.Header.Get("Location"); apiErr.Message == "" && location != "" &&
		response.StatusCode >= 300 && response.StatusCode < 400 {
		apiErr.Message = "the instance moved to " + location + ". Use that address as the host"
	}
	return nil, parseRetryAfter(response.Header.Get("Retry-After")), apiErr
}

// fillPath puts the escaped arguments in the placeholders of template, in
// order.
func fillPath(template string, arguments []string) (string, error) {
	var path strings.Builder
	rest := template
	for _, argument := range arguments {
		start := strings.IndexByte(rest, '{')
		end := strings.IndexByte(rest, '}')
		if start < 0 || end < start {
			panic("ottertrail: more arguments than placeholders in " + template)
		}
		name := rest[start+1 : end]
		// "." and ".." would move the request to another route.
		if argument == "" || argument == "." || argument == ".." {
			return "", fmt.Errorf("%w: %s must not be empty, \".\", or \"..\"", ErrInvalidArgument, name)
		}
		path.WriteString(rest[:start])
		path.WriteString(url.PathEscape(argument))
		rest = rest[end+1:]
	}
	if strings.ContainsRune(rest, '{') {
		panic("ottertrail: fewer arguments than placeholders in " + template)
	}
	path.WriteString(rest)
	return path.String(), nil
}
