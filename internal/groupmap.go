package internal

import (
	"fmt"
	"slices"
)

// DefaultMaxGroupMapBytes is the default limit on the heap the
// product-to-group mappings of one document may take. A product with one
// group is charged 144 bytes plus its ID, so the default holds more than 3
// million of them.
const DefaultMaxGroupMapBytes int64 = 512 << 20

// Heap of one entry beyond its ID, at the worst load of Go's maps:
// groupMapKeyBytes for a product (its map slot and its productGroups),
// groupMapPairBytes for a product-group pair (its slice element with append
// growth), groupMapSeenBytes for a pair in a seen set, and groupMapGroupBytes
// for a distinct group (its slot in ids).
const (
	groupMapKeyBytes   = 112
	groupMapPairBytes  = 32
	groupMapSeenBytes  = 64
	groupMapGroupBytes = 80
)

// maxScan is the number of groups up to which a product finds a repeated group
// by looking through its slice. Beyond it, the product gets a set, so that a
// product with very many groups does not take quadratic time.
const maxScan = 16

// GroupMap collects the catalog groups of each product from the
// product-to-group mappings of a document, in document order and without
// duplicates. It fails with an error matching ErrLimitExceeded once its
// estimated heap exceeds its budget.
type GroupMap struct {
	products map[string]*productGroups
	ids      map[string]string // the one copy of each group ID, shared with siblings
	n        *int64            // estimated heap, shared with siblings
	max      int64
}

// productGroups holds the groups of one product.
type productGroups struct {
	groups []string
	seen   map[string]struct{} // the groups, once there are more than maxScan
	found  bool                // whether the document has the product
}

// has reports whether the product has the group.
func (p *productGroups) has(group string) bool {
	if p.seen != nil {
		_, ok := p.seen[group]
		return ok
	}
	return slices.Contains(p.groups, group)
}

// NewGroupMap returns an empty GroupMap with a budget of max bytes. A
// negative max removes the limit.
func NewGroupMap(max int64) *GroupMap {
	return &GroupMap{
		products: make(map[string]*productGroups),
		ids:      make(map[string]string),
		n:        new(int64),
		max:      max,
	}
}

// NewSibling returns an empty GroupMap that draws on the same budget as m.
func (m *GroupMap) NewSibling() *GroupMap {
	s := NewGroupMap(m.max)
	s.n, s.ids = m.n, m.ids
	return s
}

// Add records that product belongs to group. A pair recorded before is
// ignored.
func (m *GroupMap) Add(product, group string) error {
	p, known := m.products[product]
	if known && p.has(group) {
		return nil
	}
	cost := int64(groupMapPairBytes)
	if !known {
		cost += stringBytes(len(product)) + groupMapKeyBytes
		p = &productGroups{}
	}
	switch n := len(p.groups); {
	case n == maxScan:
		cost += (maxScan + 1) * groupMapSeenBytes
	case n > maxScan:
		cost += groupMapSeenBytes
	}
	id, shared := m.ids[group]
	if !shared {
		cost += stringBytes(len(group)) + groupMapGroupBytes
		id = group
	}
	if m.max >= 0 && *m.n+cost > m.max {
		return fmt.Errorf("%w: the product-to-group mappings take more than %d bytes", ErrLimitExceeded, m.max)
	}
	*m.n += cost
	if !known {
		m.products[product] = p
	}
	if !shared {
		m.ids[id] = id
	}
	p.groups = append(p.groups, id)
	switch {
	case p.seen != nil:
		p.seen[id] = struct{}{}
	case len(p.groups) > maxScan:
		p.seen = make(map[string]struct{}, len(p.groups))
		for _, g := range p.groups {
			p.seen[g] = struct{}{}
		}
	}
	return nil
}

// Groups returns the groups of product in document order, or nil.
func (m *GroupMap) Groups(product string) []string {
	if p, ok := m.products[product]; ok {
		return p.groups
	}
	return nil
}

// SetFound records that the document has the product.
func (m *GroupMap) SetFound(product string) {
	if p, ok := m.products[product]; ok {
		p.found = true
	}
}

// Found reports whether SetFound was called for a product with groups.
func (m *GroupMap) Found(product string) bool {
	p, ok := m.products[product]
	return ok && p.found
}

// Len returns the number of products with at least one group.
func (m *GroupMap) Len() int {
	return len(m.products)
}

// stringBytes returns the heap a string of n bytes takes at most. The
// allocator rounds an allocation up to its size class: by less than 16 bytes
// below 128 bytes, by less than a quarter up to 32 KiB, and to whole 8 KiB
// pages beyond.
func stringBytes(n int) int64 {
	const page = 8 << 10
	switch {
	case n < 128:
		return int64(n+15) &^ 15
	case n <= 32<<10:
		return int64(n + n/4)
	default:
		return int64(n+page-1) &^ (page - 1)
	}
}
