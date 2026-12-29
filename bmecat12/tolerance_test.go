package bmecat12_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat12"
)

// orderHandler records the mappings and the articles it gets.
type orderHandler struct {
	mappings []*bmecat12.ArticleToCatalogGroupMap
	articles []*bmecat12.Article
}

func (h *orderHandler) HandleCatalogGroupMapping(m *bmecat12.ArticleToCatalogGroupMap) error {
	h.mappings = append(h.mappings, m)
	return nil
}

func (h *orderHandler) HandleArticle(a *bmecat12.Article) error {
	h.articles = append(h.articles, a)
	return nil
}

// TestReadMappingOrder checks that a malformed order does not fail the
// document, and that a mapping keeps its other fields.
func TestReadMappingOrder(t *testing.T) {
	const mapping = `<ARTICLE_TO_CATALOGGROUP_MAP mode="new"><ART_ID>%s</ART_ID><CATALOG_GROUP_ID>g</CATALOG_GROUP_ID>` +
		`<ARTICLE_TO_CATALOGGROUP_MAP_ORDER>%s</ARTICLE_TO_CATALOGGROUP_MAP_ORDER></ARTICLE_TO_CATALOGGROUP_MAP>`
	for order, want := range map[string]int{"4": 4, " 4\n": 4, "": 0, "1.0": 0, "abc": 0, "99999999999999999999": 0} {
		doc := `<BMECAT version="1.2"><T_UPDATE_PRODUCTS><ARTICLE><SUPPLIER_AID>a</SUPPLIER_AID></ARTICLE>` +
			fmt.Sprintf(mapping, "a", order) + fmt.Sprintf(mapping, "gone", order) + `</T_UPDATE_PRODUCTS></BMECAT>`
		h := &orderHandler{}
		if err := bmecat12.NewReader(strings.NewReader(doc)).Do(context.Background(), h); err != nil {
			t.Errorf("order %q: %v", order, err)
			continue
		}
		if len(h.articles) != 1 || len(h.articles[0].CatalogGroupIDs) != 1 {
			t.Errorf("order %q: want one article in one group, have %+v", order, h.articles)
		}
		if len(h.mappings) != 1 {
			t.Errorf("order %q: want one mapping, have %d", order, len(h.mappings))
			continue
		}
		if m := h.mappings[0]; m.Order != want || m.Mode != "new" || m.ArticleID != "gone" || m.CatalogGroupID != "g" {
			t.Errorf("order %q: have %+v", order, m)
		}
	}
}

// channelCatalog is a CatalogWriter that sends on its own channel.
type channelCatalog struct {
	funcCatalog
	tx       bmecat12.Transaction
	articles []*bmecat12.Article
}

func (c channelCatalog) Transaction() bmecat12.Transaction { return c.tx }

func (c channelCatalog) Articles(context.Context) (<-chan *bmecat12.Article, <-chan error) {
	out := make(chan *bmecat12.Article, len(c.articles))
	for _, a := range c.articles {
		out <- a
	}
	close(out)
	return out, make(chan error, 1)
}

// TestWriteNilArticle checks that the Writer skips a nil article in every
// transaction.
func TestWriteNilArticle(t *testing.T) {
	for _, tx := range []bmecat12.Transaction{bmecat12.NewCatalog, bmecat12.UpdateProducts, bmecat12.UpdatePrices} {
		var buf bytes.Buffer
		cw := channelCatalog{tx: tx, articles: []*bmecat12.Article{nil, {SupplierAID: "1"}, nil}}
		if err := bmecat12.NewWriter(&buf).Do(context.Background(), cw); err != nil {
			t.Errorf("%v: %v", tx, err)
		}
		if n := strings.Count(buf.String(), "<ARTICLE ") + strings.Count(buf.String(), "<ARTICLE>"); n != 1 {
			t.Errorf("%v: want 1 article, have %d", tx, n)
		}
	}
}
