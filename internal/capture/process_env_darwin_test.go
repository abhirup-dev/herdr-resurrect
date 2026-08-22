//go:build darwin

package capture

import (
	"encoding/binary"
	"reflect"
	"testing"
)

func TestProcargs2EnvironmentSeparatesArgvAndAppleStrings(t *testing.T) {
	data := make([]byte, 4)
	binary.LittleEndian.PutUint32(data, 3)
	data = append(data,
		[]byte("/usr/local/bin/claude\x00\x00\x00claude\x00--settings\x00MODE=argument\x00SPACE=alpha beta\x00MULTI=line1\nline2\x00\x00executable_path=/usr/local/bin/claude\x00")...,
	)
	block, err := procargs2Environment(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseNULenv(block)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"SPACE": "alpha beta", "MULTI": "line1\nline2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("environment mismatch: got %#v, want %#v", got, want)
	}
}
