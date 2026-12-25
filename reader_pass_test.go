package bmecat_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// passDoc builds a catalog with products 1 and 2 in group G. The second one
// has the given content behind its ID.
func passDoc(version, content string) string {
	product, id, mapID := "PRODUCT", "SUPPLIER_PID", "PROD_ID"
	if version == "1.2" {
		product, id, mapID = "ARTICLE", "SUPPLIER_AID", "ART_ID"
	}
	return strings.NewReplacer("{P}", product, "{ID}", id, "{MAPID}", mapID).Replace(fmt.Sprintf(`<BMECAT version=%q>
<HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER>
<T_NEW_CATALOG>
<{P}><{ID}>1</{ID}></{P}>
<{P}><{ID}>2</{ID}>%s</{P}>
<{P}_TO_CATALOGGROUP_MAP><{MAPID}>1</{MAPID}><CATALOG_GROUP_ID>G</CATALOG_GROUP_ID></{P}_TO_CATALOGGROUP_MAP>
<{P}_TO_CATALOGGROUP_MAP><{MAPID}>2</{MAPID}><CATALOG_GROUP_ID>G</CATALOG_GROUP_ID></{P}_TO_CATALOGGROUP_MAP>
</T_NEW_CATALOG></BMECAT>`, version, content))
}

// TestReadFirstPass checks what the first pass, which skips the content of
// the products, finds, and which errors it reports before any handler runs.
func TestReadFirstPass(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		cut      string // the document ends here
		wantErr  string
		products int // products handled; 0 also means no header
	}{
		{name: "valid", content: "<!-- </{P}><{P}> --><X><![CDATA[</{P}><{P}>]]></X>", products: 2},
		{name: "cut off in a product", content: "<X>text", cut: "text", wantErr: "line 5: unexpected EOF"},
		{name: "cut off behind the products", cut: "</T_NEW_CATALOG>", wantErr: "line 8: unexpected EOF"},
		{name: "cut off in a mapping", content: "\n", cut: "<CATALOG_GROUP_ID>", wantErr: "line 7: unexpected EOF"},
		{name: "mismatched tags in a product", content: "<X></Y>", wantErr: "line 5: element <X> closed by </Y>"},
		{name: "unknown entity in a product", content: "<X>&nope;</X>", wantErr: "line 5: invalid character entity &nope;", products: 1},
	}
	for _, version := range []string{"1.2", "2005"} {
		for _, tt := range tests {
			t.Run(version+" "+tt.name, func(t *testing.T) {
				doc := passDoc(version, tt.content)
				if tt.cut != "" {
					doc, _, _ = strings.Cut(doc, tt.cut)
				}
				c := &collector{}
				err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), c)
				if tt.wantErr == "" && err != nil {
					t.Fatal(err)
				}
				if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
					t.Fatalf("want error with %q, have %v", tt.wantErr, err)
				}
				if want, have := tt.products, len(c.products); want != have {
					t.Fatalf("want %d products, have %d", want, have)
				}
				if tt.products == 0 {
					if c.header != nil {
						t.Error("want no header")
					}
					return
				}
				if want, have := 2, c.header.NumberOfProducts; want != have {
					t.Errorf("want NumberOfProducts %d, have %d", want, have)
				}
				for _, p := range c.products {
					if want := []string{"G"}; !slices.Equal(want, p.CatalogGroupIDs) {
						t.Errorf("product %s: want groups %v, have %v", p.ID, want, p.CatalogGroupIDs)
					}
				}
			})
		}
	}
}
