package accounts

import "testing"

func TestNormalizeHandle(t *testing.T) {
	for in, want := range map[string]string{
		"@EntropyMakes":                         "EntropyMakes",
		"EntropyMakes":                          "EntropyMakes",
		" https://x.com/EntropyMakes ":          "EntropyMakes",
		"https://x.com/EntropyMakes/status/1":   "EntropyMakes",
		"x.com/EntropyMakes":                    "EntropyMakes",
		"https://www.tiktok.com/@entro?lang=en": "entro",
		"":                                      "",
	} {
		if got := NormalizeHandle(in); got != want {
			t.Errorf("NormalizeHandle(%q) = %q, want %q", in, got, want)
		}
	}
}
