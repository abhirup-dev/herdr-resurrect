package capture

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseNULenvPreservesValues(t *testing.T) {
	raw := []byte("SPACE= leading and trailing \x00MULTI=line one\nline two\x00EMPTY=\x00EQUALS=a=b=c\x00UNICODE=héllo\x00")
	got, err := parseNULenv(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"SPACE":   " leading and trailing ",
		"MULTI":   "line one\nline two",
		"EMPTY":   "",
		"EQUALS":  "a=b=c",
		"UNICODE": "héllo",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("environment mismatch: got %#v, want %#v", got, want)
	}
}

func TestParseNULenvRejectsLossyInput(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte("NO_EQUALS\x00"),
		[]byte("=value\x00"),
		[]byte("A=1\x00A=2\x00"),
		[]byte("A=unterminated"),
		[]byte("A=\xff\x00"),
	} {
		if _, err := parseNULenv(raw); !errors.Is(err, errProcessEnvUnavailable) {
			t.Fatalf("parseNULenv(%q) error = %v", raw, err)
		}
	}
}
