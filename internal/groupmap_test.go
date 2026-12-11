package internal

import (
	"errors"
	"slices"
	"testing"
)

func TestGroupMap(t *testing.T) {
	m := NewGroupMap(-1)
	for _, pair := range [][2]string{{"p1", "g2"}, {"p1", "g1"}, {"p2", "g1"}, {"p1", "g2"}, {"p1", "g1"}} {
		if err := m.Add(pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if want, have := []string{"g2", "g1"}, m.Groups("p1"); !slices.Equal(want, have) {
		t.Errorf("want groups %v of p1, have %v", want, have)
	}
	if want, have := []string{"g1"}, m.Groups("p2"); !slices.Equal(want, have) {
		t.Errorf("want groups %v of p2, have %v", want, have)
	}
	if have := m.Groups("p3"); have != nil {
		t.Errorf("want no groups of p3, have %v", have)
	}
	if want, have := 2, m.Len(); want != have {
		t.Errorf("want %d products, have %d", want, have)
	}
}

func TestGroupMapBudget(t *testing.T) {
	const max = 1 << 10
	m := NewGroupMap(max)
	var err error
	var added int
	for ; err == nil && added < max; added++ {
		err = m.Add("p", string(rune('a'+added%26))+string(rune('a'+added/26)))
	}
	if !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("want ErrLimitExceeded, have %v after %d pairs", err, added)
	}
	if m.n > max {
		t.Errorf("want at most %d bytes charged, have %d", max, m.n)
	}
	// A pair recorded before costs nothing, even past the budget.
	if err := m.Add("p", "aa"); err != nil {
		t.Errorf("want a repeated pair accepted, have %v", err)
	}
}
