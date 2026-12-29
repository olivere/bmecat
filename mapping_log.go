package bmecat

import "encoding/binary"

// mappingLog records the group mappings of the products as they are streamed,
// for the writer to emit behind the last product. It keeps each product ID
// once and each distinct group ID once; a mapping refers to its group by
// number, so a product with one group takes a few bytes beyond its ID.
type mappingLog struct {
	removals bool // whether to record RemovedCatalogGroupIDs
	chunks   [][]byte
	groups   []string
	index    map[string]uint64
}

// mappingLogChunk is the size of one allocation. Chunks keep a growing log from
// being copied.
const mappingLogChunk = 64 << 10

// newMappingLog returns the log for a document of the given transaction. Only a
// product update can remove mappings.
func newMappingLog(t Transaction) *mappingLog {
	return &mappingLog{removals: t == UpdateProducts, index: map[string]uint64{}}
}

// add records the mappings of p. A nil log records nothing.
func (l *mappingLog) add(p *Product) {
	if l == nil {
		return
	}
	added, removed := p.CatalogGroupIDs, p.RemovedCatalogGroupIDs
	if p.Mode == "delete" {
		added = nil // a deleted product joins no group
	}
	if !l.removals {
		removed = nil
	}
	if len(added)+len(removed) == 0 {
		return
	}
	if n := len(l.chunks); n == 0 || len(l.chunks[n-1]) >= mappingLogChunk {
		l.chunks = append(l.chunks, make([]byte, 0, mappingLogChunk+1024))
	}
	b := l.chunks[len(l.chunks)-1]
	b = binary.AppendUvarint(b, uint64(len(p.ID)))
	b = append(b, p.ID...)
	for _, ids := range [][]string{removed, added} {
		b = binary.AppendUvarint(b, uint64(len(ids)))
		for _, id := range ids {
			i, ok := l.index[id]
			if !ok {
				i = uint64(len(l.groups))
				l.index[id] = i
				l.groups = append(l.groups, id)
			}
			b = binary.AppendUvarint(b, i)
		}
	}
	l.chunks[len(l.chunks)-1] = b
}

// each calls f for every mapping in the order of the products, for each product
// its removals first. The mode is "delete" or empty.
func (l *mappingLog) each(f func(product, group, mode string) error) error {
	for _, b := range l.chunks {
		next := func() uint64 {
			v, n := binary.Uvarint(b)
			b = b[n:]
			return v
		}
		for len(b) > 0 {
			n := next()
			product := string(b[:n])
			b = b[n:]
			for _, mode := range []string{"delete", ""} {
				for range next() {
					if err := f(product, l.groups[next()], mode); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}
