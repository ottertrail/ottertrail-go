package ottertrail_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ottertrail/ottertrail-go"
)

// exampleKey is not a real key. Take yours from the project's settings.
var exampleKey = "sk_" + strings.Repeat("0123456789abcdef", 4)

func ExampleSignUserIDWithKey() {
	signature, err := ottertrail.SignUserIDWithKey("42", exampleKey)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(signature)
	// Output: f9ce1dc62773e0138b4971fbc75acaf0986230df854d6e38a0f2758850c4cb87
}

// An integer ID is signed as its decimal text. Put the same text in the page.
func ExampleSignUserIDWithKey_integer() {
	var userID int64 = 42
	id := strconv.FormatInt(userID, 10)
	signature, err := ottertrail.SignUserIDWithKey(id, exampleKey)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("data-user-id=%q data-user-signature=%q\n", id, signature)
	// Output: data-user-id="42" data-user-signature="f9ce1dc62773e0138b4971fbc75acaf0986230df854d6e38a0f2758850c4cb87"
}

func ExampleSignUserIDWithKey_errors() {
	_, err := ottertrail.SignUserIDWithKey("line\nbreak", exampleKey)
	if errors.Is(err, ottertrail.ErrInvalidUserID) {
		fmt.Println(err)
	}
	// Output: ottertrail: the user ID is not valid: it must not contain control characters
}

// Track reads the instance's address from OTTERTRAIL_HOST, and the project's
// secret key from OTTERTRAIL_SECRET_KEY.
func ExampleTrack() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	result, err := ottertrail.Track(ctx, []ottertrail.Event{{
		Name:       "subscription_started",
		UserID:     "42",
		Path:       "/checkout",
		Properties: map[string]any{"plan": "team", "seats": 5},
	}}, ottertrail.Options{Release: "api@2.3.0"})
	var trackErr *ottertrail.Error
	switch {
	case errors.As(err, &trackErr):
		// The instance refused the events, or could not be reached.
		log.Printf("Ottertrail: %d %s: %s", trackErr.StatusCode, trackErr.Code, trackErr.Message)
	case err != nil:
		// An event or an option is not valid. Nothing was sent.
		log.Print(err)
	default:
		log.Printf("stored %d events", result.Stored)
	}
}

// NewClient reads the instance's address from OTTERTRAIL_HOST, and the API key
// from OTTERTRAIL_API_KEY.
func ExampleClient() {
	client, err := ottertrail.NewClient(ottertrail.ClientOptions{})
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	answer, err := client.ListProjects(ctx, nil)
	if err != nil {
		log.Fatal(err)
	}
	// Decode the fields that you need. Other fields are ignored.
	var list struct {
		Projects []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(answer, &list); err != nil {
		log.Fatal(err)
	}

	for _, project := range list.Projects {
		report, err := client.WebAnalytics(ctx, project.ID, url.Values{"period": {"30d"}, "country": {"MY"}})
		var apiErr *ottertrail.APIError
		switch {
		case errors.As(err, &apiErr):
			// The instance refused the request.
			log.Printf("Ottertrail: %d %s: %s", apiErr.StatusCode, apiErr.Code, apiErr.Message)
		case err != nil:
			// A network error, a time-out, or an argument that is not valid.
			log.Print(err)
		default:
			log.Printf("%s: %s", project.Name, report)
		}
	}
}
