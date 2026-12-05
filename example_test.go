package ottertrail_test

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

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
