package internal

import (
	"errors"
	"fmt"
	"runtime"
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

// TestGroupMapManyGroups checks the order and the duplicates of a product around
// the number of groups where it gets a set.
func TestGroupMapManyGroups(t *testing.T) {
	m := NewGroupMap(-1)
	var want []string
	for i := range 3 * maxScan {
		group := fmt.Sprintf("g%d", i)
		want = append(want, group)
		for _, g := range []string{group, "g0", group} {
			if err := m.Add("p", g); err != nil {
				t.Fatal(err)
			}
		}
		if have := m.Groups("p"); !slices.Equal(want, have) {
			t.Fatalf("want %v, have %v", want, have)
		}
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
	if *m.n > max {
		t.Errorf("want at most %d bytes charged, have %d", max, *m.n)
	}
	// A pair recorded before costs nothing, even past the budget.
	if err := m.Add("p", "aa"); err != nil {
		t.Errorf("want a repeated pair accepted, have %v", err)
	}
}

// TestGroupMapEstimate checks that the bytes a GroupMap charges bound the
// live heap it takes, for product and group IDs of typical lengths. Every
// call to Add gets freshly allocated strings, as from the XML decoder. The
// sizes put Go's maps near their worst load, just after they grew. The
// estimate assumes that load, so at other sizes it exceeds the live heap.
// Only the upper bound protects the budget; the lower bound of a third keeps
// the estimate from drifting far above what a document really costs, with
// room for changes to Go's map layout and size classes (short IDs measure
// about 0.53 of the charge at some sizes).
func TestGroupMapEstimate(t *testing.T) {
	if testing.Short() {
		t.Skip("reads or allocates too much for the race detector")
	}
	tests := []struct {
		name             string
		products, groups int
		productID, group string // format with the product and group number
	}{
		{name: "1 group per product, 10-byte IDs", products: 250_000, groups: 1, productID: "P%09d", group: "G%05d"},
		{name: "4 groups per product, 10-byte IDs", products: 250_000, groups: 4, productID: "P%09d", group: "G%05d"},
		{name: "16 groups per product, 10-byte IDs", products: 62_500, groups: 16, productID: "P%09d", group: "G%05d"},
		{name: "17 groups per product, 10-byte IDs", products: 62_500, groups: 17, productID: "P%09d", group: "G%05d"},
		{name: "1 product, many groups", products: 1, groups: 250_000, productID: "P%09d", group: "G%09d"},
		{name: "4 groups per product, 40-byte IDs", products: 125_000, groups: 4, productID: "%040d", group: "%040d"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := liveHeap()
			m := NewGroupMap(-1)
			for p := range tt.products {
				for g := range tt.groups {
					if err := m.Add(fmt.Sprintf(tt.productID, p), fmt.Sprintf(tt.group, g)); err != nil {
						t.Fatal(err)
					}
				}
			}
			live := int64(liveHeap()) - int64(before)
			runtime.KeepAlive(m)
			t.Logf("charged %d KiB, live heap %d KiB", *m.n>>10, live>>10)
			if live > *m.n {
				t.Errorf("want live heap at most the %d KiB charged, have %d KiB", *m.n>>10, live>>10)
			}
			if live < *m.n/3 {
				t.Errorf("want live heap at least a third of the %d KiB charged, have %d KiB", *m.n>>10, live>>10)
			}
		})
	}
}

func liveHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestStringBytes(t *testing.T) {
	tests := []struct {
		n    int
		want int64
	}{
		{0, 0},
		{1, 16},
		{16, 16},
		{17, 32},
		{127, 128},
		{128, 160},
		{4097, 5121},
		{32 << 10, 40 << 10},
		{32<<10 + 1, 40 << 10},
		{1 << 20, 1 << 20},
		{1<<20 + 1, 1<<20 + 8<<10},
	}
	for _, tt := range tests {
		if have := stringBytes(tt.n); have != tt.want {
			t.Errorf("stringBytes(%d): want %d, have %d", tt.n, tt.want, have)
		}
	}
}

// TestGroupMapSiblingSharesBudget fills two siblings that each fit the budget
// alone but not together.
func TestGroupMapSiblingSharesBudget(t *testing.T) {
	m := NewGroupMap(300)
	s := m.NewSibling()
	if err := m.Add("A", "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Add("A", "2"); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("err = %v, want ErrLimitExceeded", err)
	}
	if err := m.NewSibling().Add("A", "2"); err == nil {
		t.Error("a later sibling got its own budget")
	}
	if got := s.Len(); got != 0 {
		t.Errorf("Len() = %d, want 0", got)
	}
}
