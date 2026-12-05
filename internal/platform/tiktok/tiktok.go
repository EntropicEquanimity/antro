// Package tiktok prepares posts for TikTok. antro does not post to TikTok
// (its Content Posting API needs an audited app); it builds a kit the person
// uploads by hand and reminds them at release time.
package tiktok

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

// ID is the registry id.
const ID = "tiktok"

// CaptionLimit is TikTok's caption length in characters.
const CaptionLimit = 2200

// Platform is the TikTok module. It implements the core interface and ManualHelper.
type Platform struct{}

// New returns the module.
func New() *Platform { return &Platform{} }

func (*Platform) ID() string          { return ID }
func (*Platform) Mode() platform.Mode { return platform.Manual }
func (*Platform) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		Name: "TikTok",
		Formats: map[platform.Format]string{
			platform.Long:     "Video (up to 60 minutes)",
			platform.Short:    "Video",
			platform.Carousel: "Photo mode",
		},
		Hold:         platform.HoldManual,
		CaptionLimit: CaptionLimit,
		Fields: []platform.FieldSpec{
			{Key: "privacy", Label: "Who can view", Kind: "choice", Default: "public",
				Choices: []string{"public", "friends", "private"}, Labels: []string{"Everyone", "Friends", "Only me"}},
			{Key: "allow_comments", Label: "Allow comments", Kind: "bool", Default: true},
			{Key: "allow_duet", Label: "Allow Duet", Kind: "bool", Default: true},
			{Key: "allow_stitch", Label: "Allow Stitch", Kind: "bool", Default: true},
			{Key: "ai_generated", Label: "Contains AI-generated content", Kind: "bool", Required: true,
				Help: "TikTok asks you to label realistic AI-generated video, images or audio."},
			{Key: "branded", Label: "Disclose branded content (paid promotion)", Kind: "bool", Default: false},
		},
	}
}

func (*Platform) ValidateManual(p platform.Post) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	warn := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg}) }

	text := platform.ComposeText(p.Description, p.Tags)
	if n := utf8.RuneCountInString(text); n > CaptionLimit {
		bad("caption", fmt.Sprintf("The caption is %d characters and TikTok allows %d. Shorten the description for this account.", n, CaptionLimit))
	}
	if _, set := platform.FieldBool(p, "ai_generated"); !set {
		bad("ai_generated", "Say whether this contains AI-generated content (TikTok asks).")
	}
	switch p.Format {
	case platform.Carousel:
		files := platform.KitFiles(p)
		if len(files) == 0 {
			bad("media", "Add the images first.")
		}
		if len(files) > 35 {
			bad("media", fmt.Sprintf("TikTok photo mode takes at most 35 images; this has %d.", len(files)))
		}
		for _, f := range files {
			if f.Role == "video" {
				bad("media", "Photo mode takes images only; remove the video slide.")
				break
			}
		}
	default:
		if !p.Main.Video {
			bad("media", "Add the video file first.")
			break
		}
		if p.Main.DurationMS > 60*60*1000 {
			bad("media", "TikTok accepts videos up to 60 minutes.")
		}
		if p.Format == platform.Short && p.Main.Width > 0 && p.Main.Width > p.Main.Height {
			warn("media", "This is a Short but the video is landscape; TikTok will show it with black bars.")
		}
		if p.Main.Bytes > 4<<30 {
			warn("media", "This video is over 4 GB, which TikTok's website may refuse.")
		}
	}
	return ps
}

func (*Platform) PrepareManual(p platform.Post) platform.Kit {
	text := platform.ComposeText(p.Description, p.Tags)
	k := platform.Kit{
		Text: text, Count: utf8.RuneCountInString(text), Limit: CaptionLimit,
		Files:     platform.KitFiles(p),
		OpenURL:   "https://www.tiktok.com/upload",
		OpenLabel: "Open TikTok upload",
	}
	k.Checklist = append(k.Checklist, "Press Show files and upload them (drag them into TikTok's upload page).")
	k.Checklist = append(k.Checklist, "Press Copy text and paste it into the description.")
	k.Checklist = append(k.Checklist,
		"Who can view: "+privacyLabel(platform.FieldString(p, "privacy", "public"))+".",
		"Allow: "+allowed(p),
		"AI-generated content label: "+onOff(p, "ai_generated", false)+".",
		"Disclose branded content: "+onOff(p, "branded", false)+".",
		"Press Post. Then copy the link of your video and paste it under Mark as posted.")
	return k
}

func privacyLabel(v string) string {
	switch v {
	case "friends":
		return "Friends"
	case "private":
		return "Only me"
	}
	return "Everyone"
}

func onOff(p platform.Post, key string, def bool) string {
	v, ok := platform.FieldBool(p, key)
	if !ok {
		v = def
	}
	if v {
		return "on"
	}
	return "off"
}

func allowed(p platform.Post) string {
	var on, off []string
	for _, f := range []struct{ key, name string }{{"allow_comments", "Comments"}, {"allow_duet", "Duet"}, {"allow_stitch", "Stitch"}} {
		if v, ok := platform.FieldBool(p, f.key); !ok || v {
			on = append(on, f.name)
		} else {
			off = append(off, f.name)
		}
	}
	s := strings.Join(on, ", ")
	if s == "" {
		s = "nothing"
	}
	if len(off) > 0 {
		s += " (turn off: " + strings.Join(off, ", ") + ")"
	}
	return s
}
