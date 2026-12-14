# ottertrail-go

The Go SDK for [Ottertrail](https://ottertrail.dev), web analytics and error tracking.

It signs the ID of a signed-in user on your server, so that Ottertrail can trust that the ID came from you. It also sends events of signed-in users from your server. Its `Client` reads and changes your instance's data through the [API](#read-and-change-data-with-the-api). The documentation is on [pkg.go.dev](https://pkg.go.dev/github.com/ottertrail/ottertrail-go).

## Install

```sh
go get github.com/ottertrail/ottertrail-go
```

The package is `ottertrail`. It uses only the standard library.

## Quick start

Ottertrail's tracker can attach a signed-in user's ID to events. Anyone with the project's public key can send any user ID. This SDK signs IDs on your server, so Ottertrail can check them.

1. In Ottertrail, open the project's settings. On the General tab, under Keys, press Show beside the secret key, and copy it.
2. Set `OTTERTRAIL_SECRET_KEY` in your server's environment. Replace `sk_...` with the key you copied, then start or restart your app. Keep the key out of browser code and out of source control:

   ```sh
   export OTTERTRAIL_SECRET_KEY=sk_...
   ```

3. On your server, sign the signed-in user's ID when you render their page or return their sign-in details:

   ```go
   import "github.com/ottertrail/ottertrail-go"

   // Reads the key from OTTERTRAIL_SECRET_KEY.
   signature, err := ottertrail.SignUserID(user.ID)
   if err != nil {
   	// Render the page without the user ID.
   }
   ```

   The [example with net/http](#example-with-nethttp) below shows a whole handler, with its errors.

4. Update the tracker snippet from the General tab in your page template. Replace `USER_ID` with the signed-in user's ID, and `SIGNATURE` with the signature from step 3. Use your template's HTML escaping for the ID. Leave out both attributes for visitors who are not signed in:

   ```html
   <script defer src="https://your-instance.ottertrail.app/t.js" data-key="pk_..."
     data-user-id="USER_ID" data-user-signature="SIGNATURE"></script>
   ```

   In a single-page app, return the user ID and its signature from your server. Once the tracker has loaded, call `window.ottertrail?.identify(userId, signature)` after sign-in, and when a page load restores a signed-in session. Call `window.ottertrail?.reset()` at sign-out.

5. Open your site and sign in. The user shows on the project's Users page.
6. Once your site sends a signature with every user ID, open General in the project's settings. Under Signed user IDs, turn on "Require signed user IDs". Events with a missing or wrong signature are still stored, without the user ID.
7. To check it, sign in as a user who has not used the site before. The user shows on the Users page only when the signature is correct.

## `SignUserID` and `SignUserIDWithKey`

```go
func SignUserID(userID string) (string, error)
func SignUserIDWithKey(userID, secretKey string) (string, error)
```

Both return the signature of `userID` as 64 lower-case hex characters: the HMAC-SHA256 of the trimmed ID, keyed with the project's secret key.

- `SignUserID` reads the key from the environment variable `OTTERTRAIL_SECRET_KEY`, on each call.
- `SignUserIDWithKey` takes the key as an argument, for example from your own configuration. It does not read the environment.

The user ID is trimmed first, as the tracker trims it. For an integer ID, sign its decimal text, such as `strconv.FormatInt(id, 10)`, and put the same text in the page.

The secret key is `sk_` followed by 64 lower-case hex characters. You find it in the project's settings.

Put the signature in the page beside the ID: in `data-user-signature` on the tracker's script tag, or as the second argument of `ottertrail.identify(id, signature)`.

After your site sends signatures, turn on "Require signed user IDs" in the project's settings. Events with a missing or wrong signature are still stored, without the user ID.

### Example with net/http

```go
package main

import (
	"html/template"
	"log"
	"net/http"

	"github.com/ottertrail/ottertrail-go"
)

// html/template escapes the values in the attributes.
var page = template.Must(template.New("page").Parse(`<!doctype html>
<html>
  <head>
    <script defer src="https://your-instance.ottertrail.app/t.js" data-key="pk_..."
      {{- with .}} data-user-id="{{.ID}}" data-user-signature="{{.Signature}}"{{end}}></script>
  </head>
  <body>Hello</body>
</html>
`))

type User struct{ ID string }

type identity struct{ ID, Signature string }

// currentUser stands for your own sign-in. It returns the signed-in user, or nil.
func currentUser(r *http.Request) *User { return nil }

func home(w http.ResponseWriter, r *http.Request) {
	var signedIn *identity
	if user := currentUser(r); user != nil {
		signature, err := ottertrail.SignUserID(user.ID)
		if err != nil {
			// The page still works. Its events come without the user's ID.
			log.Print(err)
		} else {
			signedIn = &identity{ID: user.ID, Signature: signature}
		}
	}
	if err := page.Execute(w, signedIn); err != nil {
		log.Print(err)
	}
}

func main() {
	http.HandleFunc("GET /{$}", home)
	log.Fatal(http.ListenAndServe(":8080", nil))
}
```

Run it with the key in the environment:

```sh
OTTERTRAIL_SECRET_KEY=sk_... go run .
```

### Keep the secret key on the server

Anyone who has the secret key can send events with any user ID. Use it only in server code. Never put it in code that runs in a browser, in a page, or in a public repository. The public key (`pk_...`) is the one that goes in the page.

### Errors

Each error wraps one of these values. Test them with `errors.Is`:

- `ErrInvalidUserID`: the user ID is not valid UTF-8, the trimmed ID is empty or longer than 200 characters, or the ID has a control character, such as a line break. Characters are counted as JavaScript counts them: an emoji or another character above U+FFFF counts 2.
- `ErrNoSecretKey`: `OTTERTRAIL_SECRET_KEY` is not set or is empty, or the key that you passed is empty.
- `ErrInvalidSecretKey`: the key is not `sk_` followed by 64 lower-case hex characters.

The ID is checked before the key. An error never contains the secret key.

## Send events from your server

`Track` sends events of signed-in users from your server, such as a payment or a cancelled subscription. Use it for what happens on your server, or for what a page must not be able to fake.

1. Set `OTTERTRAIL_SECRET_KEY` to the project's secret key, as in the [quick start](#quick-start).
2. Set `OTTERTRAIL_HOST` to the address where your instance's dashboard opens:

   ```sh
   export OTTERTRAIL_HOST=https://your-instance.ottertrail.app
   ```

3. Send the event:

   ```go
   result, err := ottertrail.Track(ctx, []ottertrail.Event{{
   	Name:       "subscription_started",
   	UserID:     user.ID,
   	Path:       "/checkout",
   	Properties: map[string]any{"plan": "team", "seats": 5},
   }}, ottertrail.Options{Release: "api@2.3.0"})
   if err != nil {
   	log.Print(err)
   }
   ```

`Track` sends 1 to 50 events in one request. It waits for the answer and returns a `Result`:

- `Stored`: the events that the instance stored.
- `TooOld`: the events that were more than 24 hours old. They are not stored.
- `Ignored`: the events that the instance did not store because of its plan, for example above the plan's events for the month.

The events show in the project's Users and on each user's page, in Retention, and in Custom events. They do not show in Web analytics: they have no visitor, so they are not in its figures, lists, or filters. They are not goals or funnel steps.

### Events

```go
type Event struct {
	Name       string
	UserID     string
	Properties map[string]any
	Path       string
	OccurredAt time.Time
	ID         string
}
```

- `Name` is required: 1 to 200 characters, without control characters. You cannot use the tracker's own names: `pageview`, `engagement`, `experiment`, `error`, `outbound_link`, `file_download`, `not_found`, and `vitals`.
- `UserID` is required: the same ID that the tracker sends for the user. It is trimmed as `SignUserID` trims it. Then it must be 1 to 200 characters on one line. It needs no signature. For an integer ID, send its decimal text, such as `strconv.FormatInt(id, 10)`.
- `Properties` is optional: at most 30. Each name has 1 to 100 characters. Each value is a string of at most 500 characters, a number, a `bool`, or `nil`. All of them together must be at most 8 KB as JSON.
- `Path` is optional, such as `/checkout`. It starts with one `/` and has at most 2,048 characters. The instance keeps only the path: it removes a query or a fragment.
- `OccurredAt` is optional. The zero time means now. The instance does not store an event that is more than 24 hours old. It refuses an event that is more than 5 minutes in the future.
- `ID` is optional: a UUID. Empty means a new random UUID. The instance stores each ID once. If you call `Track` again for the same event, set the same `ID`.

### Options

```go
type Options struct {
	Host        string
	SecretKey   string
	Environment string
	Release     string
	Timeout     time.Duration
}
```

Every option is optional.

- `Host`: the address where your instance's dashboard opens, such as `https://your-instance.ottertrail.app`. The default is `OTTERTRAIL_HOST`. It must use `https://`. `http://` works only for `localhost`, `127.0.0.1`, and `[::1]`.
- `SecretKey`: the project's secret key. The default is `OTTERTRAIL_SECRET_KEY`.
- `Environment`: 1 to 64 letters, digits, `.`, `_`, or `-`, starting with a letter or a digit. Empty means `production`.
- `Release`: your server's release, such as `api@2.3.0`. At most 200 characters, without spaces or control characters.
- `Timeout`: the limit for each attempt. The default is 10 seconds.

### Retries

`Track` sends the request again after a network error, a timeout, or an answer of 429 or 503. It tries at most 3 times. Between tries, it waits as long as the instance's `Retry-After` header says, up to 30 seconds. Without that header, it waits 1 second, then 2 seconds. Each try sends the same events with the same IDs, so the instance stores each event once.

`Track` stops when its context ends. Give it a context with a deadline if your code must not wait that long.

### Track errors

`Track` checks the events and the options before it sends anything. If one is wrong, it sends nothing and returns an error that wraps one of these values. Test them with `errors.Is`:

- `ErrInvalidEvent`: there are no events or more than 50, or an event has a field that is not valid. The message names the event, such as `events[2]`.
- `ErrInvalidUserID`: an event's user ID is not valid.
- `ErrNoHost`: `Options.Host` and `OTTERTRAIL_HOST` are both empty.
- `ErrInvalidOptions`: the host, the environment, the release, or the timeout is not valid.
- `ErrNoSecretKey` and `ErrInvalidSecretKey`: the secret key is missing or not valid.

When the instance refuses the events, or the last try fails, the error is an `*ottertrail.Error`:

```go
var trackErr *ottertrail.Error
if errors.As(err, &trackErr) {
	log.Print(trackErr.StatusCode, trackErr.Code, trackErr.Message)
}
```

- `StatusCode`: the HTTP status, such as 400. It is 0 when no answer came, for example after a network error or a timeout. Then `Err` holds the cause.
- `Code`: the instance's error code, such as `bad_event` (an event that the instance refuses), `unknown_key` (no project has the key), `too_many`, or `unavailable`.
- `Message`: the instance's message, which says what is wrong.

An error never contains the secret key.

## Read and change data with the API

`Client` calls the API of your instance, at `/api/v1`, with a person's API key. It has one method for each operation of the [API reference](https://ottertrail.dev/docs/api).

1. In Ottertrail, open the account's menu at the bottom of the rail, then **API keys**. Press **Create key**. Choose **Read only**, or **Read and write** if your code changes data. Copy the key.
2. Set `OTTERTRAIL_API_KEY` to the key, and `OTTERTRAIL_HOST` to the address where your instance's dashboard opens. Keep the key out of source control:

   ```sh
   export OTTERTRAIL_API_KEY=otk_...
   export OTTERTRAIL_HOST=https://your-instance.ottertrail.app
   ```

3. List the projects, then read Web analytics of one project for the last 30 days:

   ```go
   client, err := ottertrail.NewClient(ottertrail.ClientOptions{})
   if err != nil {
   	log.Fatal(err)
   }
   answer, err := client.ListProjects(ctx, nil)
   if err != nil {
   	log.Fatal(err)
   }
   var list struct {
   	Projects []struct {
   		ID   string `json:"id"`
   		Name string `json:"name"`
   	} `json:"projects"`
   }
   if err := json.Unmarshal(answer, &list); err != nil {
   	log.Fatal(err)
   }

   report, err := client.WebAnalytics(ctx, list.Projects[0].ID, url.Values{"period": {"30d"}})
   if err != nil {
   	log.Fatal(err)
   }
   var summary struct {
   	Current struct {
   		Visitors int `json:"visitors"`
   	} `json:"current"`
   }
   if err := json.Unmarshal(report, &summary); err != nil {
   	log.Fatal(err)
   }
   log.Printf("%s: %d visitors", list.Projects[0].Name, summary.Current.Visitors)
   ```

### The client

```go
func NewClient(opts ClientOptions) (*Client, error)

type ClientOptions struct {
	Host    string
	APIKey  string
	Timeout time.Duration
}
```

- `Host`: the address where your instance's dashboard opens. The default is `OTTERTRAIL_HOST`. It follows the same rules as the `Host` of `Track`.
- `APIKey`: a person's API key. The default is `OTTERTRAIL_API_KEY`. It is `otk_` followed by 64 lower-case hex characters.
- `Timeout`: the limit for each attempt. The default is 10 seconds.

`NewClient` checks the host and the key before any request. Its errors wrap `ErrNoHost`, `ErrInvalidOptions`, `ErrNoAPIKey`, or `ErrInvalidAPIKey`. A `Client` is safe for concurrent use.

### Methods

Each method has the name of its operation in Go's style. For example, the operation `list_projects` is `ListProjects`, and `ping_url` is `PingURL`. Each method's documentation links to its page of the API reference.

- The first argument is a `context.Context`.
- The path's arguments come next, in the path's order, as strings. For example, `client.Trace(ctx, projectID, traceID, nil)`.
- A GET method then takes the query as `url.Values`. Pass `nil` for an empty query. Repeat a value for a filter with a list, as `url.Values{"country": {"MY", "SG"}}`.
- A POST, PUT, or PATCH method then takes the body as `any`. The client sends it as JSON. Pass a map, a struct with `json` tags, or a `json.RawMessage`. A `nil` body is sent as `{}`.

A method returns the answer as `json.RawMessage`. Decode it with `json.Unmarshal` into a type of your own. A new version of the instance can add fields to an answer. `json.Unmarshal` ignores the fields that your type does not have.

A method with an empty path argument, or `.` or `..`, returns an error that wraps `ErrInvalidArgument`. It does not send the request. A body that `encoding/json` cannot encode returns the same error.

### API errors

When the instance refuses the request, the error is an `*ottertrail.APIError`:

```go
var apiErr *ottertrail.APIError
if errors.As(err, &apiErr) {
	log.Print(apiErr.StatusCode, apiErr.Code, apiErr.Message)
}
```

- `StatusCode`: the HTTP status, such as 403.
- `Code`: the instance's error code, such as `invalid_key`, `read_only`, or `too_many_requests`. It is empty when the answer does not have a code, for example an answer from a proxy.
- `Message`: the instance's message, which says what to correct.

When the request fails before an answer arrives, the error is an `*ottertrail.NetworkError`. This happens after a network error or a time-out. Its `Err` holds the cause. After a time-out, `Err` wraps `context.DeadlineExceeded`.

The client does not follow a redirect. An instance on its own domain answers its `ottertrail.app` address with 307. The `Message` of that error names the new address. Use it as the host.

An error never contains the API key. `fmt` prints a `Client` without the key.

### Retries of the client

A method tries at most 3 times. Between tries, it waits as long as the instance's `Retry-After` header says, up to 30 seconds. Without that header, it waits 1 second, then 2 seconds. A method stops when its context ends.

- GET, PUT, and PATCH try again after a network error, a time-out, or an answer of 429, 502, 503, or 504.
- POST tries again only after 429. The instance refuses a request with 429 before it changes data.

### Limits

- The answers are JSON as it came. Typed Go models for every answer come in a later version.
- All of a person's keys share 100 requests an hour on Hobby, and 300 on other plans. Above that, the instance answers 429.
- A Read and write key makes at most 30 changes an hour. All API keys of the instance together make at most 100 changes an hour. A change is a POST, PUT, or PATCH request. Above the limit, the instance answers 429 `too_many_requests`.
- A key never deletes data, so the client does not have a method that deletes. Delete data in the dashboard.
- The client reads answers of up to 32 MiB.

## Go versions

Go 1.26 and later. Each version is tested on Go 1.26 and 1.27, the releases that the Go team supports.

## License

[MIT](LICENSE)
