package bmecat_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// fullCatalogGroupSystem sets every field of the neutral tree.
func fullCatalogGroupSystem() *bmecat.CatalogGroupSystem {
	group := func(typ, id, parent, name string, order int) *bmecat.CatalogGroup {
		return &bmecat.CatalogGroup{
			Type: typ, ID: id, Name: bmecat.Localized(name), Description: bmecat.Localized("About " + name),
			ParentID: &parent, Order: order,
			Mimes: []*bmecat.Mime{{
				Type: "image/jpeg", Source: bmecat.Localized(id + ".jpg"), Descr: bmecat.Localized(name),
				Purpose: "normal", Order: 1,
			}},
			UDX:      []*bmecat.UDXField{{Name: "SYSTEM.COLOR", Value: "red"}},
			Keywords: bmecat.Localized("a", "b"),
		}
	}
	return &bmecat.CatalogGroupSystem{
		ID: "tree", Name: bmecat.Localized("Shop"), Description: bmecat.Localized("Navigation"),
		Groups: []*bmecat.CatalogGroup{
			group("root", "1", "0", "All", 1),
			group("leaf", "2", "1", "Tools & more", 2),
			group("leaf", "3", "1", "Sale", 3),
		},
	}
}

type groupsAndProducts struct {
	groups   []*bmecat.CatalogGroup
	products []*bmecat.Product
}

func (c *groupsAndProducts) HandleCatalogGroup(g *bmecat.CatalogGroup) error {
	c.groups = append(c.groups, g)
	return nil
}

func (c *groupsAndProducts) HandleProduct(p *bmecat.Product) error {
	c.products = append(c.products, p)
	return nil
}

// TestWriteCatalogGroups writes and reads back the tree and the mappings of
// every transaction in both versions.
func TestWriteCatalogGroups(t *testing.T) {
	products := func(tx bmecat.Transaction) []*bmecat.Product {
		a, b, c := fullProduct(), fullProduct(), fullProduct()
		a.ID, a.CatalogGroupIDs = "A&B", []string{"2", "3"}
		b.ID, b.CatalogGroupIDs = "B", []string{"3"}
		c.ID, c.CatalogGroupIDs = "C", nil
		for _, p := range []*bmecat.Product{a, b, c} {
			p.RemovedCatalogGroupIDs = nil
		}
		if tx == bmecat.NewCatalog {
			b.RemovedCatalogGroupIDs = []string{"2"} // ignored
		}
		if tx == bmecat.UpdateProducts {
			a.Mode, b.Mode, c.Mode = "update", "new", "update"
			c.RemovedCatalogGroupIDs = []string{"2"}
		}
		return []*bmecat.Product{a, b, c}
	}
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		for _, tx := range []bmecat.Transaction{bmecat.NewCatalog, bmecat.UpdateProducts, bmecat.UpdatePrices} {
			t.Run(version.String()+"/"+tx.String(), func(t *testing.T) {
				want := products(tx)
				var buf bytes.Buffer
				err := bmecat.NewWriter(&buf, bmecat.WithVersion(version), bmecat.WithTransaction(tx),
					bmecat.WithCatalogGroupSystem(fullCatalogGroupSystem())).
					Do(context.Background(), &sliceCatalogWriter{header: fullHeader(), products: want})
				if err != nil {
					t.Fatal(err)
				}
				var got groupsAndProducts
				if err := bmecat.NewReader(bytes.NewReader(buf.Bytes())).Do(context.Background(), &got); err != nil {
					t.Fatal(err)
				}
				var wantGroups []*bmecat.CatalogGroup
				if tx == bmecat.NewCatalog {
					wantGroups = fullCatalogGroupSystem().Groups
				}
				if !reflect.DeepEqual(got.groups, wantGroups) {
					t.Errorf("groups = %+v", got.groups)
				}
				if len(got.products) != len(want) {
					t.Fatalf("got %d products, want %d", len(got.products), len(want))
				}
				for i, p := range got.products {
					wantIDs, wantRemoved := want[i].CatalogGroupIDs, want[i].RemovedCatalogGroupIDs
					if tx != bmecat.UpdateProducts {
						wantRemoved = nil
					}
					if tx == bmecat.UpdatePrices {
						wantIDs = nil
					}
					if !slices.Equal(p.CatalogGroupIDs, wantIDs) || !slices.Equal(p.RemovedCatalogGroupIDs, wantRemoved) {
						t.Errorf("%s: groups %q removed %q, want %q and %q", p.ID, p.CatalogGroupIDs, p.RemovedCatalogGroupIDs, wantIDs, wantRemoved)
					}
				}
			})
		}
	}
}

// TestWriteNewCatalogWithoutTreeOmitsMappings checks that mappings do not point
// to groups the document does not define.
func TestWriteNewCatalogWithoutTreeOmitsMappings(t *testing.T) {
	p := fullProduct()
	p.CatalogGroupIDs = []string{"2"}
	if doc := writeXML(t, bmecat.Version12, p); strings.Contains(doc, "CATALOGGROUP_MAP") {
		t.Error("mappings written without a tree")
	}
}

// TestWriteCatalogGroupsOfDeletedProduct checks that a deleted product gets no
// new mappings; its removals are still written.
func TestWriteCatalogGroupsOfDeletedProduct(t *testing.T) {
	p := &bmecat.Product{ID: "A", Mode: "delete", CatalogGroupIDs: []string{"2"}, RemovedCatalogGroupIDs: []string{"3"}}
	var buf bytes.Buffer
	w := bmecat.NewWriter(&buf, bmecat.WithTransaction(bmecat.UpdateProducts))
	if err := w.Do(context.Background(), &sliceCatalogWriter{products: []*bmecat.Product{p}}); err != nil {
		t.Fatal(err)
	}
	doc := buf.String()
	if strings.Contains(doc, `mode="new"`) || strings.Count(doc, "<ARTICLE_TO_CATALOGGROUP_MAP") != 1 {
		t.Errorf("want one removal and nothing else in\n%s", doc)
	}
}

// TestWriteCatalogGroupMappingMemory measures what the writer keeps for the
// mappings of the products it has written.
func TestWriteCatalogGroupMappingMemory(t *testing.T) {
	const n = 100_000
	var before, after uint64
	w := bmecat.NewWriter(io.Discard, bmecat.WithCatalogGroupSystem(fullCatalogGroupSystem()))
	err := w.WriteFunc(context.Background(), nil, func(yield func(*bmecat.Product) error) error {
		before = liveHeap()
		for i := range n {
			if err := yield(&bmecat.Product{ID: fmt.Sprintf("ART-%08d", i), CatalogGroupIDs: []string{"2", "3"}}); err != nil {
				return err
			}
		}
		after = liveHeap()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if perProduct := (float64(after) - float64(before)) / n; perProduct > 30 {
		t.Errorf("the writer keeps %.0f bytes per product, want at most 30", perProduct)
	}
}
