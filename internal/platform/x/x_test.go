package x

import (
	"strings"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

func TestCount(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
	}{
		{"hello", 5},
		{"see https://example.com/a/very/long/path?with=query now", 4 + 23 + 4},
		{"你好", 4},       // Chinese counts 2 each
		{"é", 1},        // Latin-1 counts 1
		{"hi 🎮", 3 + 2}, // emoji counts 2
	} {
		if got := Count(c.text); got != c.want {
			t.Errorf("Count(%q) = %d, want %d", c.text, got, c.want)
		}
	}
}

func video(ms int64) platform.Post {
	return platform.Post{Format: platform.Short, Description: "hi", MediaPath: "/m/v.mp4", Main: platform.MediaFile{Path: "/m/v.mp4", Video: true, DurationMS: ms}}
}

func TestValidate(t *testing.T) {
	p := New()
	if ps := p.ValidateManual(video(30000)); platform.HasProblems(ps) {
		t.Fatalf("clean post: %+v", ps)
	}
	long := video(30000)
	long.Description = strings.Repeat("a", 281)
	if !platform.HasProblems(p.ValidateManual(long)) {
		t.Fatal("281 characters must block")
	}
	long.Description = strings.Repeat("好", 141)
	if !platform.HasProblems(p.ValidateManual(long)) {
		t.Fatal("141 Chinese characters (weight 282) must block")
	}
	ps := p.ValidateManual(video(200000))
	if platform.HasProblems(ps) || len(ps) != 1 {
		t.Fatalf("long video is a warning only: %+v", ps)
	}
	noVideo := video(0)
	noVideo.Main.Video = false
	if !platform.HasProblems(p.ValidateManual(noVideo)) {
		t.Fatal("a short needs a video")
	}
	img := func(n int, vid bool) platform.Post {
		c := platform.Post{Format: platform.Carousel, Description: "x"}
		for i := 0; i < n; i++ {
			c.Slides = append(c.Slides, platform.MediaFile{Path: "/m/s.jpg", Video: vid})
		}
		return c
	}
	if platform.HasProblems(p.ValidateManual(img(4, false))) || !platform.HasProblems(p.ValidateManual(img(5, false))) || !platform.HasProblems(p.ValidateManual(img(2, true))) {
		t.Fatal("carousel limits: 4 images fine, 5 blocked, video mixed blocked")
	}
}

func TestKit(t *testing.T) {
	k := New().PrepareManual(platform.Post{Format: platform.Short, Description: "Wall jumps #gamedev", Tags: []string{"gamedev", "indie"}, MediaPath: "/m/v.mp4", Main: platform.MediaFile{Path: "/m/v.mp4", Video: true},
		Fields: map[string]any{"reply_settings": "following"}})
	if k.Text != "Wall jumps #gamedev\n\n#indie" || k.Limit != 280 || k.OpenURL != "https://x.com/compose/post" || len(k.Files) != 1 || k.Files[0].Name != "v.mp4" {
		t.Fatalf("%+v", k)
	}
	if !strings.Contains(strings.Join(k.Checklist, "|"), "Accounts you follow") {
		t.Fatalf("reply setting missing: %v", k.Checklist)
	}
}
