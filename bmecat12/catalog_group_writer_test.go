package bmecat12_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat12"
)

func TestWriteCatalogGroupSystem(t *testing.T) {
	root, parent := "1", "0"
	system := &bmecat12.CatalogGroupSystem{
		ID:   "tree",
		Name: "Browse",
		Groups: []*bmecat12.CatalogGroup{
			{Type: "root", ID: root, Name: "All", ParentID: &parent},
			{Type: "leaf", ID: "2", Name: "Tools & supplies", ParentID: &root},
		},
		Description: "Browse",
	}
	for _, tc := range []struct {
		tx     bmecat12.Transaction
		system *bmecat12.CatalogGroupSystem
		groups int
		mode   string
		ids    []string
	}{
		{bmecat12.NewCatalog, system, 2, "", []string{"2"}},
		{bmecat12.NewCatalog, &bmecat12.CatalogGroupSystem{}, 0, "", []string{"2"}},
		{bmecat12.UpdateProducts, system, 0, "new", []string{"2"}},
		{bmecat12.UpdatePrices, system, 0, "", nil},
	} {
		t.Run(tc.tx.String(), func(t *testing.T) {
			mappings := []*bmecat12.ArticleToCatalogGroupMap{{Mode: tc.mode, ArticleID: "A&B", CatalogGroupID: "2"}}
			var buf bytes.Buffer
			w := bmecat12.NewWriter(&buf, bmecat12.WithCatalogGroupSystem(tc.system, mappings))
			src := catalogWriter{tx: tc.tx, articles: []*bmecat12.Article{{SupplierAID: "A&B"}, {SupplierAID: "B"}}}
			if err := w.Do(context.Background(), src); err != nil {
				t.Fatal(err)
			}

			doc := buf.String()
			tree := strings.Index(doc, "<CATALOG_GROUP_SYSTEM>")
			links := strings.Index(doc, "<ARTICLE_TO_CATALOGGROUP_MAP")
			if tc.mode != "" && !strings.Contains(doc, `<ARTICLE_TO_CATALOGGROUP_MAP mode="new">`) {
				t.Fatalf("missing mapping mode: %s", doc)
			}
			if (tree >= 0) != (tc.groups > 0) || tree > strings.Index(doc, "<ARTICLE>") {
				t.Fatalf("unexpected catalog group system or position: %s", doc)
			}
			if (links >= 0) != (len(tc.ids) > 0) || (links >= 0 && links < strings.LastIndex(doc, "</ARTICLE>")) {
				t.Fatalf("unexpected catalog group map or position: %s", doc)
			}

			var h struct {
				testHandler
				recordingHandler
			}
			if err := bmecat12.NewReader(bytes.NewReader(buf.Bytes())).Do(context.Background(), &h); err != nil {
				t.Fatal(err)
			}
			if len(h.catalogGroups) != tc.groups || len(h.articles) != 2 {
				t.Fatalf("got %d groups and %d articles", len(h.catalogGroups), len(h.articles))
			}
			if tc.groups > 0 && (h.catalogGroups[1].Name != "Tools & supplies" || h.catalogGroups[1].ID != "2") {
				t.Fatalf("unexpected leaf: %+v", h.catalogGroups[1])
			}
			if !slices.Equal(h.articles[0].CatalogGroupIDs, tc.ids) || len(h.articles[1].CatalogGroupIDs) != 0 {
				t.Fatalf("unexpected mapping: %v, %v", h.articles[0].CatalogGroupIDs, h.articles[1].CatalogGroupIDs)
			}
		})
	}
}

func TestWriteCatalogGroupRemoval(t *testing.T) {
	var buf bytes.Buffer
	remove := &bmecat12.ArticleToCatalogGroupMap{Mode: "delete", ArticleID: "A", CatalogGroupID: "2"}
	w := bmecat12.NewWriter(&buf, bmecat12.WithCatalogGroupSystem(nil, []*bmecat12.ArticleToCatalogGroupMap{remove}))
	src := catalogWriter{tx: bmecat12.UpdateProducts, articles: []*bmecat12.Article{{Mode: "update", SupplierAID: "A"}}}
	if err := w.Do(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<ARTICLE_TO_CATALOGGROUP_MAP mode="delete">`) {
		t.Fatalf("missing removal: %s", buf.String())
	}
}
