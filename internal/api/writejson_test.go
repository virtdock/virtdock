package api

import (
	"net/http/httptest"
	"testing"
)

func TestWriteJSONNilSliceIsEmptyArray(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"nil slice", []string(nil), "[]\n"},
		{"empty slice", []string{}, "[]\n"},
		{"items", []string{"a"}, "[\"a\"]\n"},
		{"nil map stays null", map[string]int(nil), "null\n"},
		{"nil", nil, "null\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeJSON(rec, 200, c.v)
			if got := rec.Body.String(); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
