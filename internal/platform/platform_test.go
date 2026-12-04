package platform

import "testing"

type fake struct{ id string }

func (f fake) ID() string                 { return f.id }
func (f fake) Mode() Mode                 { return Manual }
func (f fake) Capabilities() Capabilities { return Capabilities{Name: f.id} }

func TestRegistry(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(fake{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(fake{"tiktok"}); err != nil {
		t.Fatal(err)
	}
	if r.Register(fake{"x"}) == nil {
		t.Fatal("duplicate id must fail")
	}
	if _, ok := r.Get("tiktok"); !ok {
		t.Fatal("missing tiktok")
	}
	all := r.All()
	if len(all) != 2 || all[0].ID() != "tiktok" {
		t.Fatalf("All() = %v", all)
	}
}
