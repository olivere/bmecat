package internal

import "fmt"

// DefaultMaxGroupMapBytes is the default limit on the heap the
// product-to-group mappings of one document may take. A product with one
// group is charged 240 bytes plus its two IDs, so the default holds some 2
// million of them.
const DefaultMaxGroupMapBytes int64 = 512 << 20

// Heap of one entry beyond its ID, at the worst load of Go's maps:
// groupMapKeyBytes for a product (its map slot and its productGroups),
// groupMapPairBytes for a product-group pair (its slot in the pair set and
// its slice element with append growth).
const (
	groupMapKeyBytes  = 112
	groupMapPairBytes = 128
)

// GroupMap collects the catalog groups of each product from the
// product-to-group mappings of a document, in document order and without
// duplicates. It fails with an error matching ErrLimitExceeded once its
// estimated heap exceeds its budget.
type GroupMap struct {
	products map[string]*productGroups
	seen     map[groupPair]struct{}
	n        *int64 // estimated heap, shared with siblings
	max      int64
}

// productGroups holds the groups of one product. The pair set refers to the
// product by this pointer, so the map key is the only copy of a product ID
// the GroupMap keeps, however many groups the product has.
type productGroups struct {
	groups []string
	found  bool // whether the document has the product
}

type groupPair struct {
	product *productGroups
	group   string
}

// NewGroupMap returns an empty GroupMap with a budget of max bytes. A
// negative max removes the limit.
func NewGroupMap(max int64) *GroupMap {
	return &GroupMap{
		products: make(map[string]*productGroups),
		seen:     make(map[groupPair]struct{}),
		n:        new(int64),
		max:      max,
	}
}

// NewSibling returns an empty GroupMap that draws on the same budget as m.
func (m *GroupMap) NewSibling() *GroupMap {
	s := NewGroupMap(m.max)
	s.n = m.n
	return s
}

// Add records that product belongs to group. A pair recorded before is
// ignored.
func (m *GroupMap) Add(product, group string) error {
	p, known := m.products[product]
	if known {
		if _, ok := m.seen[groupPair{p, group}]; ok {
			return nil
		}
	}
	cost := stringBytes(len(group)) + groupMapPairBytes
	if !known {
		cost += stringBytes(len(product)) + groupMapKeyBytes
	}
	if m.max >= 0 && *m.n+cost > m.max {
		return fmt.Errorf("%w: the product-to-group mappings take more than %d bytes", ErrLimitExceeded, m.max)
	}
	*m.n += cost
	if !known {
		p = &productGroups{}
		m.products[product] = p
	}
	p.groups = append(p.groups, group)
	m.seen[groupPair{p, group}] = struct{}{}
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
