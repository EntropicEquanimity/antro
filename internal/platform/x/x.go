// Package x prepares posts for X. antro does not post to X (the API is paid);
// it validates the post, builds a kit the person pastes and attaches by hand,
// and reminds them at release time.
package x

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

// ID is the registry id.
const ID = "x"

// TextLimit is X's post length for standard accounts.
const TextLimit = 280

// urlWeight is what every link counts as, whatever its length.
const urlWeight = 23

// Platform is the X module. It implements the core interface and ManualHelper.
type Platform struct{}

// New returns the module.
func New() *Platform { return &Platform{} }

func (*Platform) ID() string          { return ID }
func (*Platform) Mode() platform.Mode { return platform.Manual }
func (*Platform) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		Name: "X",
		Formats: map[platform.Format]string{
			platform.Long:     "Video post",
			platform.Short:    "Video post",
			platform.Carousel: "Post with up to 4 images",
		},
		Hold:         platform.HoldManual,
		CaptionLimit: TextLimit,
		Fields: []platform.FieldSpec{
			{Key: "reply_settings", Label: "Who can reply", Kind: "choice", Default: "everyone",
				Choices: []string{"everyone", "following", "verified", "mentioned"},
				Labels:  []string{"Everyone", "Accounts you follow", "Verified accounts", "Only accounts you mention"},
				Help:    "Shown in the checklist so you set it on X's post box."},
			{Key: "alt_text", Label: "Image description (alt text)", Kind: "textarea", Max: 1000,
				Help: "Pasted into X's \"Add description\" for the first image."},
		},
	}
}

var urlRe = regexp.MustCompile(`https?://[^\s]+`)

// Count is X's own length of text: a link counts 23, characters in the
// ranges X treats as narrow count 1, everything else (Chinese, Japanese,
// Korean, emoji) counts 2. A post may hold up to 280.
func Count(text string) int {
	n := 0
	rest := urlRe.ReplaceAllStringFunc(text, func(string) string { n += urlWeight; return "" })
	for _, r := range rest {
		if r <= 4351 || (r >= 8192 && r <= 8205) || (r >= 8208 && r <= 8223) || (r >= 8242 && r <= 8247) {
			n++
		} else {
			n += 2
		}
	}
	return n
}

func (*Platform) ValidateManual(p platform.Post) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	warn := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg}) }

	text := platform.ComposeText(p.Description, p.Tags)
	if c := Count(text); c > TextLimit {
		bad("caption", fmt.Sprintf("The text is %d long and X allows %d (links count 23, Chinese characters count 2). Shorten the description for this account.", c, TextLimit))
	}
	if strings.TrimSpace(text) == "" {
		warn("caption", "The text is empty; the post will be media only.")
	}
	switch p.Format {
	case platform.Carousel:
		files := platform.KitFiles(p)
		videos := 0
		for _, f := range files {
			if f.Role == "video" {
				videos++
			}
		}
		switch {
		case len(files) > 4:
			bad("media", fmt.Sprintf("X takes at most 4 images in a post; this has %d. Remove some slides.", len(files)))
		case videos > 0 && len(files) > 1:
			bad("media", "X can't mix a video with other files in one post. Use only images, or a single video.")
		}
	default:
		if !p.Main.Video {
			bad("media", "Add the video file first.")
			break
		}
		if p.Main.DurationMS > 140_000 {
			warn("media", "This video is over 2 min 20 s. Standard X accounts can't post it; only Premium can.")
		}
		if p.Main.Bytes > 512<<20 {
			warn("media", "This video is over 512 MB, which X may refuse.")
		}
	}
	return ps
}

func (*Platform) PrepareManual(p platform.Post) platform.Kit {
	text := platform.ComposeText(p.Description, p.Tags)
	k := platform.Kit{
		Text: text, Count: Count(text), Limit: TextLimit,
		Files:     platform.KitFiles(p),
		OpenURL:   "https://x.com/compose/post",
		OpenLabel: "Open X",
	}
	k.Checklist = append(k.Checklist, "Press Copy text, then paste it into the post box.")
	if len(k.Files) > 0 {
		k.Checklist = append(k.Checklist, "Press Show files, then drag the file(s) into the post box in the order shown.")
	}
	if p.Format == platform.Carousel && platform.FieldString(p, "alt_text", "") != "" {
		k.Checklist = append(k.Checklist, "Add the image description: "+platform.FieldString(p, "alt_text", ""))
	}
	k.Checklist = append(k.Checklist, "Who can reply: "+replyLabel(platform.FieldString(p, "reply_settings", "everyone"))+".")
	k.Checklist = append(k.Checklist, "Press Post. Then copy the link of your post (share menu) and paste it under Mark as posted.")
	return k
}

func replyLabel(v string) string {
	switch v {
	case "following":
		return "Accounts you follow"
	case "verified":
		return "Verified accounts"
	case "mentioned":
		return "Only accounts you mention"
	}
	return "Everyone"
}
