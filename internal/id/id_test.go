package id

import (
	"testing"
	"time"
)

func TestULID(t *testing.T) {
	a := At(time.UnixMilli(1000))
	b := At(time.UnixMilli(2000))
	if len(a) != 26 || len(b) != 26 {
		t.Fatalf("length: %q %q", a, b)
	}
	if !(a[:10] < b[:10]) {
		t.Fatalf("not time-sortable: %s %s", a, b)
	}
	if New() == New() {
		t.Fatal("ids repeat")
	}
	// Known timestamp prefix: 0 ms -> ten zeros.
	if p := At(time.UnixMilli(0))[:10]; p != "0000000000" {
		t.Fatalf("prefix %s", p)
	}
}
