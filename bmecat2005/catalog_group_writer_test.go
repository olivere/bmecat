package bmecat2005_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat2005"
)

func TestWriteCatalogGroupSystem(t *testing.T) {
	root, parent := "1", "0"
	system := &bmecat2005.CatalogGroupSystem{
		ID:   "tree",
		Name: bmecat2005.Localized("Browse"),
		Groups: []*bmecat2005.CatalogGroup{
			{Type: "root", ID: root, Name: bmecat2005.Localized("All"), ParentID: &parent},
			{Type: "leaf", ID: "2", Name: bmecat2005.LocalizedStrings{{Lang: "eng", Value: "Tools & supplies"}, {Lang: "deu", Value: "Werkzeug"}}, ParentID: &root},
		},
		Description: bmecat2005.Localized("Browse"),
	}
	for _, tc := range []struct {
		tx     bmecat2005.Transaction
		system *bmecat2005.CatalogGroupSystem
		groups int
		mode   string
		ids    []string
	}{
		{bmecat2005.NewCatalog, system, 2, "", []string{"2"}},
		{bmecat2005.NewCatalog, &bmecat2005.CatalogGroupSystem{}, 0, "", []string{"2"}},
		{bmecat2005.UpdateProducts, system, 0, "new", []string{"2"}},
		{bmecat2005.UpdatePrices, system, 0, "", nil},
	} {
		t.Run(tc.tx.String(), func(t *testing.T) {
			mappings := []*bmecat2005.ProductToCatalogGroupMap{{Mode: tc.mode, ProductID: "A&B", CatalogGroupID: "2"}}
			var buf bytes.Buffer
			w := bmecat2005.NewWriter(&buf, bmecat2005.WithCatalogGroupSystem(tc.system, mappings))
			src := catalogWriter{tx: tc.tx, products: []*bmecat2005.Product{{SupplierPID: "A&B"}, {SupplierPID: "B"}}}
			if err := w.Do(context.Background(), src); err != nil {
				t.Fatal(err)
			}

			doc := buf.String()
			tree := strings.Index(doc, "<CATALOG_GROUP_SYSTEM>")
			links := strings.Index(doc, "<PRODUCT_TO_CATALOGGROUP_MAP")
			if tc.mode != "" && !strings.Contains(doc, `<PRODUCT_TO_CATALOGGROUP_MAP mode="new">`) {
				t.Fatalf("missing mapping mode: %s", doc)
			}
			if (tree >= 0) != (tc.groups > 0) || tree > strings.Index(doc, "<PRODUCT>") {
				t.Fatalf("unexpected catalog group system or position: %s", doc)
			}
			if (links >= 0) != (len(tc.ids) > 0) || (links >= 0 && links < strings.LastIndex(doc, "</PRODUCT>")) {
				t.Fatalf("unexpected catalog group map or position: %s", doc)
			}

			var h struct {
				testHandler
				recordingHandler
			}
			if err := bmecat2005.NewReader(bytes.NewReader(buf.Bytes())).Do(context.Background(), &h); err != nil {
				t.Fatal(err)
			}
			if len(h.catalogGroups) != tc.groups || len(h.products) != 2 {
				t.Fatalf("got %d groups and %d products", len(h.catalogGroups), len(h.products))
			}
			if tc.groups > 0 && (h.catalogGroups[1].Name.Get("eng") != "Tools & supplies" || h.catalogGroups[1].ID != "2") {
				t.Fatalf("unexpected leaf: %+v", h.catalogGroups[1])
			}
			if !slices.Equal(h.products[0].CatalogGroupIDs, tc.ids) || len(h.products[1].CatalogGroupIDs) != 0 {
				t.Fatalf("unexpected mapping: %v, %v", h.products[0].CatalogGroupIDs, h.products[1].CatalogGroupIDs)
			}
		})
	}
}

func TestWriteCatalogGroupRemoval(t *testing.T) {
	var buf bytes.Buffer
	remove := &bmecat2005.ProductToCatalogGroupMap{Mode: "delete", ProductID: "A", CatalogGroupID: "2"}
	w := bmecat2005.NewWriter(&buf, bmecat2005.WithCatalogGroupSystem(nil, []*bmecat2005.ProductToCatalogGroupMap{remove}))
	src := catalogWriter{tx: bmecat2005.UpdateProducts, products: []*bmecat2005.Product{{Mode: "update", SupplierPID: "A"}}}
	if err := w.Do(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<PRODUCT_TO_CATALOGGROUP_MAP mode="delete">`) {
		t.Fatalf("missing removal: %s", buf.String())
	}
}
