package bmecat2005_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat2005"
)

// yieldMappings is a mapping producer over a fixed list.
func yieldMappings(mappings ...*bmecat2005.ProductToCatalogGroupMap) func(func(*bmecat2005.ProductToCatalogGroupMap) error) error {
	return func(yield func(*bmecat2005.ProductToCatalogGroupMap) error) error {
		for _, m := range mappings {
			if err := yield(m); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestWriteCatalogGroupSystem(t *testing.T) {
	system := &bmecat2005.CatalogGroupSystem{
		ID:   "tree",
		Name: bmecat2005.Localized("Browse"),
		Groups: []*bmecat2005.CatalogGroup{
			{Type: "root", ID: "1", Name: bmecat2005.Localized("All")},
			{Type: "leaf", ID: "2", Name: bmecat2005.LocalizedStrings{{Lang: "eng", Value: "Tools & supplies"}, {Lang: "deu", Value: "Werkzeug"}}, ParentID: new("1")},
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
			mapping := &bmecat2005.ProductToCatalogGroupMap{Mode: tc.mode, ProductID: "A&B", CatalogGroupID: "2"}
			var buf bytes.Buffer
			w := bmecat2005.NewWriter(&buf, bmecat2005.WithCatalogGroupSystem(tc.system), bmecat2005.WithCatalogGroupMappings(yieldMappings(mapping)))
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
	w := bmecat2005.NewWriter(&buf, bmecat2005.WithCatalogGroupMappings(yieldMappings(remove)))
	src := catalogWriter{tx: bmecat2005.UpdateProducts, products: []*bmecat2005.Product{{Mode: "update", SupplierPID: "A"}}}
	if err := w.Do(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `<PRODUCT_TO_CATALOGGROUP_MAP mode="delete">`) {
		t.Fatalf("missing removal: %s", buf.String())
	}
}

func TestWriteCatalogGroupMappingModes(t *testing.T) {
	for _, tc := range []struct {
		tx      bmecat2005.Transaction
		mode    string
		want    string // the start tag
		wantErr bool
	}{
		{tx: bmecat2005.NewCatalog, want: "<PRODUCT_TO_CATALOGGROUP_MAP>"},
		{tx: bmecat2005.NewCatalog, mode: "new", want: "<PRODUCT_TO_CATALOGGROUP_MAP>"},
		{tx: bmecat2005.NewCatalog, mode: "delete", wantErr: true},
		{tx: bmecat2005.UpdateProducts, want: `<PRODUCT_TO_CATALOGGROUP_MAP mode="new">`},
		{tx: bmecat2005.UpdateProducts, mode: "delete", want: `<PRODUCT_TO_CATALOGGROUP_MAP mode="delete">`},
	} {
		t.Run(tc.tx.String()+"/"+tc.mode, func(t *testing.T) {
			m := &bmecat2005.ProductToCatalogGroupMap{Mode: tc.mode, ProductID: "A", CatalogGroupID: "2"}
			var buf bytes.Buffer
			w := bmecat2005.NewWriter(&buf, bmecat2005.WithCatalogGroupMappings(yieldMappings(nil, m)))
			err := w.Do(context.Background(), catalogWriter{tx: tc.tx, products: []*bmecat2005.Product{{SupplierPID: "A"}}})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error: %t", err, tc.wantErr)
			}
			if !strings.Contains(buf.String(), tc.want) {
				t.Errorf("missing %s in\n%s", tc.want, buf.String())
			}
			if m.Mode != tc.mode {
				t.Errorf("Do changed the caller's mode to %q", m.Mode)
			}
		})
	}
}

// TestWriteCatalogGroupMappingsProducer checks that the producer runs once,
// after the last product, that its error reaches the caller, and that a price
// update does not call it.
func TestWriteCatalogGroupMappingsProducer(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		tx        bmecat2005.Transaction
		err       error
		wantCalls int
	}{
		{tx: bmecat2005.NewCatalog, wantCalls: 1},
		{tx: bmecat2005.UpdateProducts, err: boom, wantCalls: 1},
		{tx: bmecat2005.UpdatePrices, wantCalls: 0},
	} {
		t.Run(tc.tx.String(), func(t *testing.T) {
			var written, calls int
			w := bmecat2005.NewWriter(
				io.Discard,
				bmecat2005.WithProgress(func(n int) { written = n }),
				bmecat2005.WithCatalogGroupMappings(func(func(*bmecat2005.ProductToCatalogGroupMap) error) error {
					calls++
					if written != 2 {
						t.Errorf("producer called after %d of 2 products", written)
					}
					return tc.err
				}),
			)
			err := w.Do(context.Background(), catalogWriter{tx: tc.tx, products: []*bmecat2005.Product{{SupplierPID: "A"}, {SupplierPID: "B"}}})
			if !errors.Is(err, tc.err) {
				t.Errorf("err = %v, want %v", err, tc.err)
			}
			if calls != tc.wantCalls {
				t.Errorf("producer called %d times, want %d", calls, tc.wantCalls)
			}
		})
	}
}

// TestCatalogGroupElements pins the element order the DTD prescribes.
func TestCatalogGroupElements(t *testing.T) {
	group := &bmecat2005.CatalogGroup{
		Type: "root", ID: "1", Name: bmecat2005.Localized("All"), Order: 3,
		MimeInfo: &bmecat2005.MimeInfo{Mimes: []*bmecat2005.Mime{{Source: bmecat2005.Localized("a.jpg")}}},
		UDX:      &bmecat2005.UserDefinedExtensions{Fields: bmecat2005.UserDefinedExtensionFields{{Name: "A", Value: "b"}}},
		Keywords: bmecat2005.Localized("k"),
	}
	mapping := &bmecat2005.ProductToCatalogGroupMap{ProductID: "A", CatalogGroupID: "1", Order: 4, SupplierIDRef: &bmecat2005.IDRef{Type: "duns", Value: "S"}}
	for _, tc := range []struct {
		in   any
		want string
	}{
		{group, `<CATALOG_STRUCTURE type="root"><GROUP_ID>1</GROUP_ID><GROUP_NAME>All</GROUP_NAME><PARENT_ID>0</PARENT_ID>` +
			`<GROUP_ORDER>3</GROUP_ORDER><MIME_INFO><MIME><MIME_SOURCE>a.jpg</MIME_SOURCE></MIME></MIME_INFO>` +
			`<USER_DEFINED_EXTENSIONS><UDX.A>b</UDX.A></USER_DEFINED_EXTENSIONS><KEYWORD>k</KEYWORD></CATALOG_STRUCTURE>`},
		{mapping, "<PRODUCT_TO_CATALOGGROUP_MAP><PROD_ID>A</PROD_ID><SUPPLIER_IDREF type=\"duns\">S</SUPPLIER_IDREF><CATALOG_GROUP_ID>1</CATALOG_GROUP_ID>" +
			"<PRODUCT_TO_CATALOGGROUP_MAP_ORDER>4</PRODUCT_TO_CATALOGGROUP_MAP_ORDER></PRODUCT_TO_CATALOGGROUP_MAP>"},
	} {
		got, err := xml.Marshal(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("got  %s\nwant %s", got, tc.want)
		}
		back := reflect.New(reflect.TypeOf(tc.in).Elem()).Interface()
		if err := xml.Unmarshal(got, back); err != nil {
			t.Fatal(err)
		}
		if again, err := xml.Marshal(back); err != nil || string(again) != tc.want {
			t.Errorf("read back and written again: %s, %v", again, err)
		}
	}
}
