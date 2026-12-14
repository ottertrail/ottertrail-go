package ottertrail_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ottertrail/ottertrail-go"
)

// specOperation is an operation of testdata/openapi.json.
type specOperation struct {
	id, method, path string
}

func readSpec(t *testing.T) []specOperation {
	t.Helper()
	text, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(text, &spec); err != nil {
		t.Fatal(err)
	}
	var operations []specOperation
	for path, items := range spec.Paths {
		for method, op := range items {
			operations = append(operations, specOperation{op.OperationID, strings.ToUpper(method), path})
		}
	}
	return operations
}

// methodName is the operationId in Go's style, as the README describes it:
// list_projects is ListProjects, and ping_url is PingURL.
func methodName(operationID string) string {
	var name strings.Builder
	for word := range strings.SplitSeq(operationID, "_") {
		switch word {
		case "id", "url":
			name.WriteString(strings.ToUpper(word))
		default:
			name.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return name.String()
}

// The client has one method for each operation of the API, with the
// operation's HTTP method and path, and no method for an operation that the
// API does not have.
func TestEveryOperationHasAMethod(t *testing.T) {
	operations := readSpec(t)
	if len(operations) < 76 {
		t.Fatalf("testdata/openapi.json has %d operations, want at least 76", len(operations))
	}
	in := newInstance(t, answer{status: 200, body: `{"ok":true}`})
	client := newClient(t, in.URL)
	value := reflect.ValueOf(client)
	placeholder := regexp.MustCompile(`\{[^}]+\}`)
	named := map[string]bool{}

	for _, op := range operations {
		name := methodName(op.id)
		named[name] = true
		t.Run(op.id, func(t *testing.T) {
			m := value.MethodByName(name)
			if !m.IsValid() {
				t.Fatalf("the client has no method %s for %s %s", name, op.method, op.path)
			}
			arguments := []reflect.Value{reflect.ValueOf(context.Background())}
			n := 0
			wantPath := placeholder.ReplaceAllStringFunc(op.path, func(string) string {
				n++
				arguments = append(arguments, reflect.ValueOf("a b/"+string(rune('0'+n))))
				return "a%20b%2F" + string(rune('0'+n))
			})
			wantQuery, wantBody := "", ""
			if op.method == "GET" {
				arguments = append(arguments, reflect.ValueOf(url.Values{"probe": {"1"}}))
				wantQuery = "probe=1"
			} else {
				arguments = append(arguments, reflect.ValueOf(any(map[string]int{"probe": 1})))
				wantBody = `{"probe":1}`
			}
			if got, want := m.Type().NumIn(), len(arguments); got != want {
				t.Fatalf("%s takes %d arguments, want %d", name, got, want)
			}
			before := len(in.sent())
			results := m.Call(arguments)
			if err := results[1].Interface(); err != nil {
				t.Fatal(err)
			}
			if got := string(results[0].Interface().(json.RawMessage)); got != `{"ok":true}` {
				t.Errorf("returned %s", got)
			}
			requests := in.sent()[before:]
			if len(requests) != 1 {
				t.Fatalf("sent %d requests, want 1", len(requests))
			}
			r := requests[0]
			if r.method != op.method || r.rawPath != wantPath || r.query != wantQuery || string(r.body) != wantBody {
				t.Errorf("sent %s %s?%s %s, want %s %s?%s %s", r.method, r.rawPath, r.query, r.body, op.method, wantPath, wantQuery, wantBody)
			}
		})
	}

	// Methods that are not operations of the API.
	others := map[string]bool{"String": true, "GoString": true}
	clientType := reflect.TypeFor[*ottertrail.Client]()
	for i := range clientType.NumMethod() {
		name := clientType.Method(i).Name
		if !named[name] && !others[name] {
			t.Errorf("the method %s names an operation that testdata/openapi.json does not have", name)
		}
	}
	if got, want := clientType.NumMethod(), len(operations)+len(others); got != want {
		t.Errorf("the client has %d methods, want %d", got, want)
	}
}

func TestMethodNames(t *testing.T) {
	for _, name := range []string{"ListProjects", "WebAnalytics", "UpdateCheck", "PingURL"} {
		if _, ok := reflect.TypeFor[*ottertrail.Client]().MethodByName(name); !ok {
			t.Errorf("the client has no method %s", name)
		}
	}
}
