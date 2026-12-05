# ottertrail-go

The Go SDK for [Ottertrail](https://ottertrail.dev), web analytics and error tracking.

Version 0.1 signs the ID of a signed-in user on your server, so that Ottertrail can trust that the ID came from you. The documentation is on [pkg.go.dev](https://pkg.go.dev/github.com/ottertrail/ottertrail-go).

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
6. Once your site sends a signature with every user ID, open General in the project's settings. Under Signed user IDs, turn on "Only accept signed user IDs". Events with a missing or wrong signature are still stored, without the user ID.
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

After your site sends signatures, turn on "Only accept signed user IDs" in the project's settings. Events with a missing or wrong signature are still stored, without the user ID.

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

## Go versions

Go 1.26 and later. Each version is tested on Go 1.26 and 1.27, the releases that the Go team supports.

## License

[MIT](LICENSE)
