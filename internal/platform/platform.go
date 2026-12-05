// Package platform defines what a social platform module must provide and keeps a
// registry of them. Adding a platform = one new package that implements Platform
// and registers itself; the UI and validation are driven by Capabilities.
//
// The core interface is small. What a platform can do beyond that is expressed as
// optional interfaces (OAuthConnector, Publisher, StatsSource in contracts.go),
// which callers discover with a type assertion. A manual platform implements
// none of them; a future platform that signs in differently adds its own.
package platform

import (
	"fmt"
	"sort"
	"sync"
)

// Mode says whether antro publishes itself or prepares a kit for the person.
type Mode string

const (
	Auto   Mode = "auto"
	Manual Mode = "manual"
)

// Hold says who releases a scheduled post.
type Hold string

const (
	HoldPlatform Hold = "platform" // the platform stores the release time (PC can be off)
	HoldApp      Hold = "app"      // antro publishes at release time (PC must be on)
	HoldManual   Hold = "manual"   // the person posts after a reminder
)

// Format is a kind of content item.
type Format string

const (
	Long     Format = "long"
	Short    Format = "short"
	Carousel Format = "carousel"
)

// Capabilities describe a platform to the rest of antro.
type Capabilities struct {
	Name         string            // display name, e.g. "YouTube"
	Formats      map[Format]string // supported formats and the platform's name for each
	Hold         Hold
	CaptionLimit int
	TitleLimit   int // 0 = no title field
	// CancelDeletes is true when cancelling an uploaded, scheduled post
	// deletes it on the platform (Facebook); false when it is only set back
	// to private (YouTube).
	CancelDeletes bool
	// Fields lists the per-post target fields this platform accepts. The UI and
	// the API describe a post's form from it; see FieldSpec.
	Fields []FieldSpec
}

// Platform is implemented by every platform module.
type Platform interface {
	ID() string // stable registry id: "youtube", "instagram", ...
	Mode() Mode
	Capabilities() Capabilities
}

// Registry holds the available platforms.
type Registry struct {
	mu sync.RWMutex
	m  map[string]Platform
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{m: map[string]Platform{}} }

// Register adds p; registering the same id twice is a programming error.
func (r *Registry) Register(p Platform) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.m[p.ID()]; dup {
		return fmt.Errorf("platform %q registered twice", p.ID())
	}
	r.m[p.ID()] = p
	return nil
}

// Get returns the platform with id.
func (r *Registry) Get(id string) (Platform, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.m[id]
	return p, ok
}

// All returns every platform, sorted by id.
func (r *Registry) All() []Platform {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Platform, 0, len(r.m))
	for _, p := range r.m {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}
