package internal

import "fmt"

// DefaultMaxGroupMapBytes is the default limit on the heap the
// product-to-group mappings of one document may take. A product with one
// group takes about 250 bytes, so the default holds some 2 million of them.
const DefaultMaxGroupMapBytes int64 = 512 << 20

// Approximate heap of one entry beyond its strings: groupMapKeyBytes for a
// product in the map, groupMapPairBytes for a product-group pair (its slice
// element with growth, and its entry in the duplicate set).
const (
	groupMapKeyBytes  = 112
	groupMapPairBytes = 128
)

// GroupMap collects the catalog groups of each product from the
// product-to-group mappings of a document, in document order and without
// duplicates. It fails with an error matching ErrLimitExceeded once its
// estimated heap exceeds its budget.
type GroupMap struct {
	groups map[string][]string
	seen   map[groupPair]struct{}
	n, max int64
}

type groupPair struct{ product, group string }

// NewGroupMap returns an empty GroupMap with a budget of max bytes. A
// negative max removes the limit.
func NewGroupMap(max int64) *GroupMap {
	return &GroupMap{
		groups: make(map[string][]string),
		seen:   make(map[groupPair]struct{}),
		max:    max,
	}
}

// Add records that product belongs to group. A pair recorded before is
// ignored.
func (m *GroupMap) Add(product, group string) error {
	pair := groupPair{product, group}
	if _, ok := m.seen[pair]; ok {
		return nil
	}
	cost := int64(len(group) + groupMapPairBytes)
	ids, ok := m.groups[product]
	if !ok {
		cost += int64(len(product) + groupMapKeyBytes)
	}
	if m.max >= 0 && m.n+cost > m.max {
		return fmt.Errorf("%w: the product-to-group mappings take more than %d bytes", ErrLimitExceeded, m.max)
	}
	m.n += cost
	m.seen[pair] = struct{}{}
	m.groups[product] = append(ids, group)
	return nil
}

// Groups returns the groups of product in document order, or nil.
func (m *GroupMap) Groups(product string) []string {
	return m.groups[product]
}

// Len returns the number of products with at least one group.
func (m *GroupMap) Len() int {
	return len(m.groups)
}
