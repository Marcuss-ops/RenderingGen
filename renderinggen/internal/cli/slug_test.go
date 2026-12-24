package cli

import "testing"

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"New York":          "new-york",
		"  Italy  ":         "italy",
		"Cornwall:UK":       "cornwall-uk",
		"A__B":              "a-b",
		"St. John's":        "st-john-s",
		"---":               "",
		"Romano d'Ezzelino": "romano-d-ezzelino",
	}
	for input, want := range cases {
		if got := Slugify(input); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", input, got, want)
		}
	}
}
