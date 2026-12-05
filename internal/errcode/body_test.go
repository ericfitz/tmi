package errcode

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// jsonFields returns the JSON field names of a struct type.
func jsonFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func propertyNames(m map[string]any) []string {
	var out []string
	for k := range asMap(m["properties"]) {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestBodyMatchesSpec pins Body and BodyDetails to the spec: their JSON field
// sets must equal the property sets of Error and OAuthError (and of their
// details objects), so a handler cannot emit an undocumented key.
func TestBodyMatchesSpec(t *testing.T) {
	spec := loadSpec(t)
	schemas := asMap(asMap(spec["components"])["schemas"])
	body := jsonFields(reflect.TypeOf(Body{}))
	details := jsonFields(reflect.TypeOf(BodyDetails{}))
	for _, name := range []string{"Error", "OAuthError"} {
		schema := asMap(schemas[name])
		if got := propertyNames(schema); !reflect.DeepEqual(got, body) {
			t.Errorf("%s properties %v != Body fields %v", name, got, body)
		}
		if got := propertyNames(asMap(asMap(schema["properties"])["details"])); !reflect.DeepEqual(got, details) {
			t.Errorf("%s details properties %v != BodyDetails fields %v", name, got, details)
		}
	}
}

func TestBodyAlwaysEmitsErrorAndDescription(t *testing.T) {
	raw, err := json.Marshal(Body{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"error", "error_description"} {
		if _, ok := m[k]; !ok {
			t.Errorf("empty Body must still emit %q, got %s", k, raw)
		}
	}
	for _, k := range []string{"error_uri", "details"} {
		if _, ok := m[k]; ok {
			t.Errorf("empty Body must omit %q, got %s", k, raw)
		}
	}
}

func TestBodyDetailsJSON(t *testing.T) {
	raw, err := json.Marshal(Body{Error: Conflict, ErrorDescription: "d", Details: DetailsWithCode(DetailIdentityAlreadyBound)})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"error":"conflict","error_description":"d","details":{"code":"identity_already_bound"}}`
	if string(raw) != want {
		t.Errorf("got %s, want %s", raw, want)
	}
}
