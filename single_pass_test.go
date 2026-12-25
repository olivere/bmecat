package bmecat_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// singlePassDocs holds one catalog per version with a catalog group, a
// classification group, and two products mapped to the catalog group.
var singlePassDocs = []struct {
	name    string
	doc     string
	product string // element name of a product
}{
	{"1.2", singlePassDoc("1.2", "ARTICLE", "SUPPLIER_AID", "ART_ID"), "ARTICLE"},
	{"2005", singlePassDoc("2005", "PRODUCT", "SUPPLIER_PID", "PROD_ID"), "PRODUCT"},
}

func singlePassDoc(version, product, id, mapID string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<BMECAT version=%q><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER><T_NEW_CATALOG>`, version)
	b.WriteString(`<CLASSIFICATION_SYSTEM><CLASSIFICATION_GROUPS><CLASSIFICATION_GROUP type="leaf"><CLASSIFICATION_GROUP_ID>19</CLASSIFICATION_GROUP_ID></CLASSIFICATION_GROUP></CLASSIFICATION_GROUPS></CLASSIFICATION_SYSTEM>`)
	b.WriteString(`<CATALOG_GROUP_SYSTEM><CATALOG_STRUCTURE type="leaf"><GROUP_ID>G</GROUP_ID><GROUP_NAME>Tools</GROUP_NAME></CATALOG_STRUCTURE></CATALOG_GROUP_SYSTEM>`)
	for i := range 2 {
		fmt.Fprintf(&b, `<%s><%s>%d</%s></%s>`, product, id, i, id, product)
	}
	for i := range 2 {
		fmt.Fprintf(&b, `<%s_TO_CATALOGGROUP_MAP><%s>%d</%s><CATALOG_GROUP_ID>G</CATALOG_GROUP_ID></%s_TO_CATALOGGROUP_MAP>`, product, mapID, i, mapID, product)
	}
	b.WriteString(`</T_NEW_CATALOG></BMECAT>`)
	return b.String()
}

// eventHandler records everything the Reader reports, in order.
type eventHandler struct {
	events   []any
	complete int
}

func (h *eventHandler) add(v any) error { h.events = append(h.events, v); return nil }

func (h *eventHandler) HandleHeader(v *bmecat.Header) error             { return h.add(v) }
func (h *eventHandler) HandleCatalogGroup(v *bmecat.CatalogGroup) error { return h.add(v) }
func (h *eventHandler) HandleProduct(v *bmecat.Product) error           { return h.add(v) }
func (h *eventHandler) HandleComplete()                                 { h.complete++ }

func (h *eventHandler) HandleClassificationGroup(v *bmecat.ClassificationGroup) error {
	return h.add(v)
}

// TestReadSinglePass checks that a single pass reports the same elements in
// the same order as two passes, without the counts and the group mappings.
func TestReadSinglePass(t *testing.T) {
	for _, tt := range singlePassDocs {
		t.Run(tt.name, func(t *testing.T) {
			var two, one eventHandler
			if err := bmecat.NewReader(strings.NewReader(tt.doc)).Do(context.Background(), &two); err != nil {
				t.Fatal(err)
			}
			if err := bmecat.NewReader(strings.NewReader(tt.doc), bmecat.WithSinglePass()).Do(context.Background(), &one); err != nil {
				t.Fatal(err)
			}

			// Clear what only two passes can report, and check it was there.
			for _, e := range two.events {
				switch e := e.(type) {
				case *bmecat.Header:
					if e.NumberOfProducts != 2 || e.NumberOfCatalogGroups != 1 || e.NumberOfClassificationGroups != 1 {
						t.Errorf("two passes: want counts 2, 1, 1, have %+v", e)
					}
					e.NumberOfProducts, e.NumberOfCatalogGroups, e.NumberOfClassificationGroups = 0, 0, 0
				case *bmecat.Product:
					if want := []string{"G"}; !slices.Equal(e.CatalogGroupIDs, want) {
						t.Errorf("two passes: want CatalogGroupIDs %v, have %v", want, e.CatalogGroupIDs)
					}
					e.CatalogGroupIDs = nil
				}
			}
			if want, have := 5, len(one.events); want != have {
				t.Fatalf("want %d events, have %d", want, have)
			}
			if !reflect.DeepEqual(two.events, one.events) {
				t.Errorf("events differ:\n two passes: %+v\nsingle pass: %+v", two.events, one.events)
			}
			if one.complete != 1 {
				t.Errorf("want HandleComplete called once, have %d", one.complete)
			}
		})
	}
}

// TestReadSinglePassProgress checks the pass numbers the progress callback
// gets with and without WithSinglePass.
func TestReadSinglePassProgress(t *testing.T) {
	for _, tt := range singlePassDocs {
		t.Run(tt.name, func(t *testing.T) {
			passes := func(options ...bmecat.ReaderOption) []int {
				var have []int
				options = append(options, bmecat.WithReaderProgress(func(pass int, _ int64) {
					have = append(have, pass)
				}))
				if err := bmecat.NewReader(strings.NewReader(tt.doc), options...).Do(context.Background(), &eventHandler{}); err != nil {
					t.Fatal(err)
				}
				return slices.Compact(have)
			}
			if want, have := []int{1, 2}, passes(); !slices.Equal(want, have) {
				t.Errorf("two passes: want passes %v, have %v", want, have)
			}
			if want, have := []int{1}, passes(bmecat.WithSinglePass()); !slices.Equal(want, have) {
				t.Errorf("single pass: want passes %v, have %v", want, have)
			}
		})
	}
}

// TestReadSinglePassLateError checks when a truncated document is reported:
// before any handler is called with two passes, after the products before the
// cut with a single one.
func TestReadSinglePassLateError(t *testing.T) {
	for _, tt := range singlePassDocs {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.doc[:strings.LastIndex(tt.doc, "</"+tt.product+">")]

			var two, one eventHandler
			if err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), &two); err == nil {
				t.Error("two passes: want an error, have nil")
			}
			if len(two.events) != 0 {
				t.Errorf("two passes: want no events, have %d", len(two.events))
			}
			if err := bmecat.NewReader(strings.NewReader(doc), bmecat.WithSinglePass()).Do(context.Background(), &one); err == nil {
				t.Error("single pass: want an error, have nil")
			}
			// Header, two groups and the first product.
			if want, have := 4, len(one.events); want != have {
				t.Errorf("single pass: want %d events, have %d", want, have)
			}
			if one.complete != 0 {
				t.Errorf("single pass: want no HandleComplete, have %d", one.complete)
			}
		})
	}
}

// TestReadSinglePassStopsAtHeader checks that io.EOF from HandleHeader stops
// the Reader before it reads the products: the document is cut off behind the
// first one, which two passes report as an error.
func TestReadSinglePassStopsAtHeader(t *testing.T) {
	for _, tt := range singlePassDocs {
		t.Run(tt.name, func(t *testing.T) {
			doc := tt.doc[:strings.Index(tt.doc, "</"+tt.product+">")]
			h := &eofHeaderHandler{}
			if err := bmecat.NewReader(strings.NewReader(doc), bmecat.WithSinglePass()).Do(context.Background(), h); err != nil {
				t.Fatalf("want nil error, have %v", err)
			}
			if h.products != 0 {
				t.Errorf("want 0 products after io.EOF, have %d", h.products)
			}
		})
	}
}

// TestReadSinglePassLimits checks that the element limit still bounds a
// product, and that a canceled context stops a single pass.
func TestReadSinglePassLimits(t *testing.T) {
	for _, tt := range singlePassDocs {
		t.Run(tt.name, func(t *testing.T) {
			huge := "<" + tt.product + "><KEYWORD>" + strings.Repeat("k", 256<<10)
			doc := strings.Replace(tt.doc, "<"+tt.product+">", huge+"</KEYWORD>", 1)
			r := bmecat.NewReader(strings.NewReader(doc), bmecat.WithSinglePass(), bmecat.WithMaxElementBytes(64<<10))
			if err := r.Do(context.Background(), &eventHandler{}); !errors.Is(err, bmecat.ErrLimitExceeded) {
				t.Errorf("want ErrLimitExceeded, have %v", err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			r = bmecat.NewReader(strings.NewReader(tt.doc), bmecat.WithSinglePass())
			if err := r.Do(ctx, &eventHandler{}); !errors.Is(err, context.Canceled) {
				t.Errorf("want context.Canceled, have %v", err)
			}
		})
	}
}
