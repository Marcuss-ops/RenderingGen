package contentaddress

import (
	"strings"
	"testing"
)

func TestIsCanonical(t *testing.T) {
	valid := strings.Repeat("a", SHA256HexLen)
	if !IsCanonical(valid) {
		t.Fatalf("canonical address %q rejected", valid)
	}
	cases := []struct {
		name  string
		value string
	}{
		{name: "empty", value: ""},
		{name: "too short", value: valid[:SHA256HexLen-1]},
		{name: "too long", value: valid + "a"},
		{name: "uppercase", value: strings.Repeat("A", SHA256HexLen)},
		{name: "mixed case", value: "A" + valid[1:]},
		{name: "non-hex", value: "g" + valid[1:]},
		{name: "prefix", value: "sha256:" + valid[:SHA256HexLen-7]},
		{name: "space", value: valid[:SHA256HexLen-1] + " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if IsCanonical(tc.value) {
				t.Fatalf("non-canonical address %q accepted", tc.value)
			}
		})
	}
}
