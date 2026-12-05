package ottertrail_test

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

// This server puts the signed-in user's ID and its signature on the tracker's
// script tag. Run it with the key in the environment:
//
//	OTTERTRAIL_SECRET_KEY=sk_... go run .
func ExampleSignUserID() {
	http.HandleFunc("GET /{$}", home)
	log.Fatal(http.ListenAndServe(":8080", nil))
}
