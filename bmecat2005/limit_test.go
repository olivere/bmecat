package bmecat2005_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat2005"
)

// limitDoc builds a one-product catalog with details at the end of
// PRODUCT_DETAILS.
func limitDoc(details string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><BMECAT version="2005"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER>` +
		`<T_NEW_CATALOG><PRODUCT><SUPPLIER_PID>1</SUPPLIER_PID><PRODUCT_DETAILS><DESCRIPTION_SHORT>Widget</DESCRIPTION_SHORT>` +
		details + `</PRODUCT_DETAILS></PRODUCT></T_NEW_CATALOG></BMECAT>`
}

func TestReadLimits(t *testing.T) {
	const limit = 64 << 10
	description := limitDoc("<DESCRIPTION_LONG>" + strings.Repeat("a", 4*limit) + "</DESCRIPTION_LONG>")
	keywords := limitDoc(strings.Repeat("<KEYWORD>k</KEYWORD>", 4*limit/20))
	tests := []struct {
		name    string
		doc     string
		opts    []bmecat2005.ReaderOption
		wantErr string // empty when the read must succeed
	}{
		{name: "token within the default", doc: description},
		{name: "element within the default", doc: keywords},
		{name: "token over the token limit", doc: description, opts: []bmecat2005.ReaderOption{bmecat2005.WithMaxTokenBytes(limit)}, wantErr: "an XML token is larger than 65536 bytes"},
		{name: "token over the element limit", doc: description, opts: []bmecat2005.ReaderOption{bmecat2005.WithMaxTokenBytes(-1), bmecat2005.WithMaxElementBytes(limit)}, wantErr: "element PRODUCT is larger than 65536 bytes"},
		{name: "element over the element limit", doc: keywords, opts: []bmecat2005.ReaderOption{bmecat2005.WithMaxElementBytes(limit)}, wantErr: "element PRODUCT is larger than 65536 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &testHandler{}
			err := bmecat2005.NewReader(strings.NewReader(tt.doc), tt.opts...).Do(context.Background(), h)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want no error, have %v", err)
				}
				if want, have := 1, len(h.products); want != have {
					t.Fatalf("want %d product, have %d", want, have)
				}
				return
			}
			if !errors.Is(err, bmecat2005.ErrLimitExceeded) {
				t.Fatalf("want ErrLimitExceeded, have %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("want error containing %q, have %v", tt.wantErr, err)
			}
			if len(h.products) != 0 {
				t.Errorf("want no product handled, have %d", len(h.products))
			}
		})
	}
}

func TestReadCatalogGroupMapLimit(t *testing.T) {
	var maps strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&maps, `<PRODUCT_TO_CATALOGGROUP_MAP><PROD_ID>1</PROD_ID><CATALOG_GROUP_ID>G%d</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>`, i)
	}
	doc := strings.Replace(limitDoc(""), "</T_NEW_CATALOG>", maps.String()+"</T_NEW_CATALOG>", 1)

	h := &testHandler{}
	err := bmecat2005.NewReader(strings.NewReader(doc), bmecat2005.WithMaxCatalogGroupMapBytes(64<<10)).Do(context.Background(), h)
	if !errors.Is(err, bmecat2005.ErrLimitExceeded) {
		t.Fatalf("want ErrLimitExceeded, have %v", err)
	}

	h = &testHandler{}
	if err := bmecat2005.NewReader(strings.NewReader(doc)).Do(context.Background(), h); err != nil {
		t.Fatalf("want no error with the default budget, have %v", err)
	}
	if want, have := 1000, len(h.products[0].CatalogGroupIDs); want != have {
		t.Errorf("want %d catalog groups, have %d", want, have)
	}
}
