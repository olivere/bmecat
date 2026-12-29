package bmecat_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// TestWriteUpdatePrices writes a price update from a complete product. The
// DTDs allow only the ID, the prices and the user-defined extensions.
func TestWriteUpdatePrices(t *testing.T) {
	for version, want := range map[bmecat.Version][]string{
		bmecat.Version12:   {"SUPPLIER_AID", "ARTICLE_PRICE_DETAILS", "USER_DEFINED_EXTENSIONS"},
		bmecat.Version2005: {"SUPPLIER_PID", "PRODUCT_PRICE_DETAILS", "USER_DEFINED_EXTENSIONS"},
	} {
		t.Run(version.String(), func(t *testing.T) {
			in := fullProduct()
			in.Mode = "new"
			var buf bytes.Buffer
			err := bmecat.NewWriter(&buf, bmecat.WithVersion(version), bmecat.WithTransaction(bmecat.UpdatePrices)).
				Do(context.Background(), &sliceCatalogWriter{header: fullHeader(), products: []*bmecat.Product{in}})
			if err != nil {
				t.Fatal(err)
			}

			if got := productChildren(t, buf.String()); !slices.Equal(slices.Compact(got), want) {
				t.Errorf("children = %q, want %q", got, want)
			}

			got := read(t, buf.String()).products[0]
			wantProduct := &bmecat.Product{
				ID: in.ID, Mode: "update", Prices: in.Prices, PriceDetails: in.PriceDetails, UDX: in.UDX,
			}
			if !reflect.DeepEqual(got, wantProduct) {
				t.Errorf("read back\n got: %+v\nwant: %+v", got, wantProduct)
			}
		})
	}
}

// productChildren returns the names of the elements directly below the first
// ARTICLE or PRODUCT of doc.
func productChildren(t *testing.T, doc string) []string {
	t.Helper()
	var product struct {
		Children []struct{ XMLName xml.Name } `xml:",any"`
	}
	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "ARTICLE" && se.Name.Local != "PRODUCT" {
			continue
		}
		if err := dec.DecodeElement(&product, &se); err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(product.Children))
		for i, c := range product.Children {
			names[i] = c.XMLName.Local
		}
		return names
	}
}
