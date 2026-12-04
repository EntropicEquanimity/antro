package uploads

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanPath(t *testing.T) {
	dir := t.TempDir()
	touch := func(n string) string {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mp4 := touch("Movie_015.mp4")
	touch("Clip.mp4")
	touch("Clip.mov")
	png := touch("board.png")

	cases := []struct{ in, want, err string }{
		{mp4, mp4, ""},
		{`"` + mp4 + `"`, mp4, ""},                 // Copy as path
		{"  " + mp4 + " ", mp4, ""},                // stray spaces
		{filepath.Join(dir, "Movie_015"), mp4, ""}, // hidden extension
		{filepath.Join(dir, "Clip"), filepath.Join(dir, "Clip"), "Clip.mp4, Clip.mov"},
		{filepath.Join(dir, "nope"), filepath.Join(dir, "nope"), ""},
		{"", "", ""},
	}
	for _, c := range cases {
		got, err := CleanPath(c.in, VideoExts)
		if got != c.want || (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("CleanPath(%q) = %q, %v; want %q, %q", c.in, got, err, c.want, c.err)
		}
	}
	if got, _ := CleanPath(filepath.Join(dir, "board"), ImageExts); got != png {
		t.Errorf("image: %q", got)
	}
	if got, _ := CleanPath(filepath.Join(dir, "board"), VideoExts); got == png {
		t.Error("a video path must not resolve to an image")
	}
}
