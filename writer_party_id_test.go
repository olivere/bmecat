package bmecat_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// TestPartyIDType checks the type of BUYER_ID and SUPPLIER_ID as written, and
// that the reader reports it.
func TestPartyIDType(t *testing.T) {
	tests := []struct {
		version         bmecat.Version
		typ             string
		buyer, supplier string // written; empty means no attribute
	}{
		{bmecat.Version12, "", "buyer_specific", "supplier_specific"},
		{bmecat.Version12, "duns", "duns", "duns"},
		{bmecat.Version12, "gln", "iln", "iln"},
		{bmecat.Version2005, "", "", ""},
		{bmecat.Version2005, "gln", "gln", "gln"},
	}
	for _, tt := range tests {
		t.Run(tt.version.String()+"/"+tt.typ, func(t *testing.T) {
			header := &bmecat.Header{
				Catalog:  &bmecat.Catalog{ID: "C", Version: "1.0", Language: "eng"},
				Buyer:    &bmecat.Buyer{ID: "B", Name: "Buyer", IDType: tt.typ},
				Supplier: &bmecat.Supplier{ID: "S", Name: "Supplier", IDType: tt.typ},
			}
			var buf bytes.Buffer
			err := bmecat.NewWriter(&buf, bmecat.WithVersion(tt.version)).
				Do(context.Background(), &sliceCatalogWriter{header: header, products: []*bmecat.Product{fullProduct()}})
			if err != nil {
				t.Fatal(err)
			}
			attr := func(typ string) string {
				if typ == "" {
					return ""
				}
				return ` type="` + typ + `"`
			}
			for _, want := range []string{
				"<BUYER_ID" + attr(tt.buyer) + ">B</BUYER_ID>",
				"<SUPPLIER_ID" + attr(tt.supplier) + ">S</SUPPLIER_ID>",
			} {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("no %s in\n%s", want, buf.String())
				}
			}
			got := read(t, buf.String()).header
			if got.Buyer.IDType != tt.buyer || got.Supplier.IDType != tt.supplier {
				t.Errorf("read types %q and %q, want %q and %q", got.Buyer.IDType, got.Supplier.IDType, tt.buyer, tt.supplier)
			}
		})
	}
}
