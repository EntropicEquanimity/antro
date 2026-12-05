package tiktok

import (
	"strings"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

func post() platform.Post {
	return platform.Post{Format: platform.Short, Description: "hi", Tags: []string{"gamedev"}, MediaPath: "/m/v.mp4",
		Main:   platform.MediaFile{Path: "/m/v.mp4", Video: true, Width: 1080, Height: 1920, DurationMS: 20000},
		Fields: map[string]any{"ai_generated": false, "allow_duet": false}}
}

func TestValidate(t *testing.T) {
	p := New()
	if ps := p.ValidateManual(post()); platform.HasProblems(ps) {
		t.Fatalf("clean: %+v", ps)
	}
	unanswered := post()
	delete(unanswered.Fields, "ai_generated")
	if !platform.HasProblems(p.ValidateManual(unanswered)) {
		t.Fatal("the AI label question must be answered")
	}
	long := post()
	long.Description = strings.Repeat("好", 2201)
	if !platform.HasProblems(p.ValidateManual(long)) {
		t.Fatal("2201 characters must block")
	}
	wide := post()
	wide.Main.Width, wide.Main.Height = 1920, 1080
	if ps := p.ValidateManual(wide); platform.HasProblems(ps) || len(ps) != 1 {
		t.Fatalf("landscape short is a warning: %+v", ps)
	}
	photos := platform.Post{Format: platform.Carousel, Fields: map[string]any{"ai_generated": true}, Slides: []platform.MediaFile{{Path: "/m/a.jpg"}, {Path: "/m/b.jpg"}}}
	if platform.HasProblems(p.ValidateManual(photos)) {
		t.Fatal("photo mode with two images is fine")
	}
}

func TestKit(t *testing.T) {
	k := New().PrepareManual(post())
	list := strings.Join(k.Checklist, "|")
	for _, want := range []string{"Everyone", "turn off: Duet", "AI-generated content label: off", "Disclose branded content: off"} {
		if !strings.Contains(list, want) {
			t.Errorf("checklist lacks %q: %v", want, k.Checklist)
		}
	}
	if k.Text != "hi\n\n#gamedev" || k.OpenURL != "https://www.tiktok.com/upload" {
		t.Fatalf("%+v", k)
	}
}
