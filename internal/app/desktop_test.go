package app

import (
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf16"
)

func decodeScript(t *testing.T, enc string) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

// Whatever the notice says, it must reach PowerShell only as environment
// values, never inside the script.
func TestToastTextNeverEntersScript(t *testing.T) {
	nasty := []string{"it’s", "‘x’; calc #", `say "hi"`, "$(calc)", "`n", "a'b; Start-Process calc; '", "</text>", "nul\x00byte"}
	script := decodeScript(t, toastCommand())
	if script != toastScript {
		t.Fatal("encoded script differs from the fixed script")
	}
	for _, n := range nasty {
		env := toastEnv(nil, n, n, n)
		if len(env) != 3 {
			t.Fatalf("env = %v", env)
		}
		if strings.Contains(script, n) {
			t.Errorf("script contains %q", n)
		}
		for _, e := range env {
			if strings.ContainsRune(e, 0) {
				t.Errorf("NUL left in %q", e)
			}
		}
	}
	if got := toastEnv(nil, "it’s $(x) `y` \"z\"", "", "")[0]; got != "ANTRO_TOAST_TITLE=it’s $(x) `y` \"z\"" {
		t.Errorf("text changed: %q", got)
	}
}
