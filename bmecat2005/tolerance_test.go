package bmecat2005_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat2005"
)

// orderHandler records the mappings and the products it gets.
type orderHandler struct {
	mappings []*bmecat2005.ProductToCatalogGroupMap
	products []*bmecat2005.Product
}

func (h *orderHandler) HandleCatalogGroupMapping(m *bmecat2005.ProductToCatalogGroupMap) error {
	h.mappings = append(h.mappings, m)
	return nil
}

func (h *orderHandler) HandleProduct(a *bmecat2005.Product) error {
	h.products = append(h.products, a)
	return nil
}

// TestReadMappingOrder checks that a malformed order does not fail the
// document, and that a mapping keeps its other fields.
func TestReadMappingOrder(t *testing.T) {
	const mapping = `<PRODUCT_TO_CATALOGGROUP_MAP mode="new"><PROD_ID>%s</PROD_ID><CATALOG_GROUP_ID>g</CATALOG_GROUP_ID>` +
		`<PRODUCT_TO_CATALOGGROUP_MAP_ORDER>%s</PRODUCT_TO_CATALOGGROUP_MAP_ORDER></PRODUCT_TO_CATALOGGROUP_MAP>`
	for order, want := range map[string]int{"4": 4, " 4\n": 4, "": 0, "1.0": 0, "abc": 0, "99999999999999999999": 0} {
		doc := `<BMECAT version="2005"><T_UPDATE_PRODUCTS><PRODUCT><SUPPLIER_PID>a</SUPPLIER_PID></PRODUCT>` +
			fmt.Sprintf(mapping, "a", order) + fmt.Sprintf(mapping, "gone", order) + `</T_UPDATE_PRODUCTS></BMECAT>`
		h := &orderHandler{}
		if err := bmecat2005.NewReader(strings.NewReader(doc)).Do(context.Background(), h); err != nil {
			t.Errorf("order %q: %v", order, err)
			continue
		}
		if len(h.products) != 1 || len(h.products[0].CatalogGroupIDs) != 1 {
			t.Errorf("order %q: want one product in one group, have %+v", order, h.products)
		}
		if len(h.mappings) != 1 {
			t.Errorf("order %q: want one mapping, have %d", order, len(h.mappings))
			continue
		}
		if m := h.mappings[0]; m.Order != want || m.Mode != "new" || m.ProductID != "gone" || m.CatalogGroupID != "g" {
			t.Errorf("order %q: have %+v", order, m)
		}
	}
}

// channelCatalog is a CatalogWriter that sends on its own channel.
type channelCatalog struct {
	funcCatalog
	tx       bmecat2005.Transaction
	products []*bmecat2005.Product
}

func (c channelCatalog) Transaction() bmecat2005.Transaction { return c.tx }

func (c channelCatalog) Products(context.Context) (<-chan *bmecat2005.Product, <-chan error) {
	out := make(chan *bmecat2005.Product, len(c.products))
	for _, a := range c.products {
		out <- a
	}
	close(out)
	return out, make(chan error, 1)
}

// TestWriteNilProduct checks that the Writer skips a nil product in every
// transaction.
func TestWriteNilProduct(t *testing.T) {
	for _, tx := range []bmecat2005.Transaction{bmecat2005.NewCatalog, bmecat2005.UpdateProducts, bmecat2005.UpdatePrices} {
		var buf bytes.Buffer
		cw := channelCatalog{tx: tx, products: []*bmecat2005.Product{nil, {SupplierPID: "1"}, nil}}
		if err := bmecat2005.NewWriter(&buf).Do(context.Background(), cw); err != nil {
			t.Errorf("%v: %v", tx, err)
		}
		if n := strings.Count(buf.String(), "<PRODUCT ") + strings.Count(buf.String(), "<PRODUCT>"); n != 1 {
			t.Errorf("%v: want 1 product, have %d", tx, n)
		}
	}
}
