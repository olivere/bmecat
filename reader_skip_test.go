package bmecat_test

import (
	"context"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// headerHandler wants no products.
type headerHandler struct {
	products  int
	completed bool
}

func (h *headerHandler) HandleHeader(hdr *bmecat.Header) error {
	h.products = hdr.NumberOfProducts
	return nil
}

func (h *headerHandler) HandleComplete() { h.completed = true }

// mappingOnlyHandler wants only the mappings of products that are not in the
// document, for which the Reader needs the IDs of the products.
type mappingOnlyHandler struct{ mappings []string }

func (h *mappingOnlyHandler) HandleCatalogGroupMapping(m *bmecat.CatalogGroupMapping) error {
	h.mappings = append(h.mappings, m.ProductID)
	return nil
}

// TestReadSkipsUnwantedProducts checks that the Reader reports an invalid
// value in a product only to a handler that needs the products, and that
// broken markup fails for every handler.
func TestReadSkipsUnwantedProducts(t *testing.T) {
	const badPrice = "<{P}_PRICE_DETAILS><{P}_PRICE><PRICE_AMOUNT>x</PRICE_AMOUNT></{P}_PRICE></{P}_PRICE_DETAILS>"
	for _, version := range []string{"1.2", "2005"} {
		read := func(content string, handler any) error {
			doc := passDoc(version, content)
			return bmecat.NewReader(strings.NewReader(doc), bmecat.WithMaxElementBytes(64<<10)).Do(context.Background(), handler)
		}
		for name, content := range map[string]string{
			"valid":     "",
			"bad price": badPrice,
			"large":     strings.Repeat("<X>x</X>", 64<<10),
		} {
			h := &headerHandler{}
			if err := read(content, h); err != nil {
				t.Errorf("%s, %s: %v", version, name, err)
			}
			if h.products != 2 || !h.completed {
				t.Errorf("%s, %s: want 2 products and completion, have %+v", version, name, h)
			}
			if name == "valid" {
				continue
			}
			if err := read(content, &collector{}); err == nil {
				t.Errorf("%s, %s: want an error for a product handler", version, name)
			}
			if err := read(content, &mappingOnlyHandler{}); err == nil {
				t.Errorf("%s, %s: want an error for a mapping handler", version, name)
			}
		}
		if err := read("<X></Y>", &headerHandler{}); err == nil {
			t.Errorf("%s: want an error for mismatched tags", version)
		}
		h := &mappingOnlyHandler{}
		if err := read("", h); err != nil || len(h.mappings) != 0 {
			t.Errorf("%s: want no mappings, have %v, %v", version, h.mappings, err)
		}
	}
}
