package bmecat_test

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/olivere/bmecat"
)

// catalogPrinter implements the neutral handler interfaces it cares about.
// The same handler works for BMEcat 1.2 and 2005 input.
type catalogPrinter struct{}

// These assertions turn a misspelled handler method into a compile error.
var (
	_ bmecat.HeaderHandler  = catalogPrinter{}
	_ bmecat.ProductHandler = catalogPrinter{}
)

func (catalogPrinter) HandleHeader(h *bmecat.Header) error {
	fmt.Printf("Catalog %q (BMEcat %s)\n", h.Catalog.Name.Value(), h.Version)
	return nil
}

func (catalogPrinter) HandleProduct(p *bmecat.Product) error {
	fmt.Printf("- %s: %s (GTIN %s)\n", p.ID, p.DescriptionShort.Value(), p.GTIN)
	return nil
}

// Example reads a catalog through the version-neutral facade. bmecat.NewReader
// auto-detects the version, so the same code ingests 1.2 and 2005 documents.
func Example() {
	const doc = `<?xml version="1.0" encoding="UTF-8"?>
<BMECAT version="2005" xmlns="http://www.bmecat.org/bmecat/2005">
  <HEADER>
    <CATALOG>
      <LANGUAGE>deu</LANGUAGE>
      <CATALOG_ID>CAT1</CATALOG_ID>
      <CATALOG_VERSION>1.0</CATALOG_VERSION>
      <CATALOG_NAME>Spring Catalog</CATALOG_NAME>
    </CATALOG>
    <SUPPLIER><SUPPLIER_NAME>SupplyCo</SUPPLIER_NAME></SUPPLIER>
  </HEADER>
  <T_NEW_CATALOG>
    <PRODUCT>
      <SUPPLIER_PID>1000</SUPPLIER_PID>
      <PRODUCT_DETAILS>
        <DESCRIPTION_SHORT>Widget</DESCRIPTION_SHORT>
        <INTERNATIONAL_PID type="gtin">1234567890123</INTERNATIONAL_PID>
      </PRODUCT_DETAILS>
      <PRODUCT_ORDER_DETAILS><ORDER_UNIT>PCE</ORDER_UNIT></PRODUCT_ORDER_DETAILS>
      <PRODUCT_PRICE_DETAILS>
        <PRODUCT_PRICE price_type="net_customer"><PRICE_AMOUNT>9.99</PRICE_AMOUNT></PRODUCT_PRICE>
      </PRODUCT_PRICE_DETAILS>
    </PRODUCT>
  </T_NEW_CATALOG>
</BMECAT>`

	r := bmecat.NewReader(strings.NewReader(doc))
	if err := r.Do(context.Background(), catalogPrinter{}); err != nil {
		panic(err)
	}
	// Output:
	// Catalog "Spring Catalog" (BMEcat 2005)
	// - 1000: Widget (GTIN 1234567890123)
}

// ExampleReader_DetectVersion shows how to detect a document's BMEcat version
// without consuming it.
func ExampleReader_DetectVersion() {
	const doc = `<BMECAT version="1.2"><HEADER></HEADER><T_NEW_CATALOG></T_NEW_CATALOG></BMECAT>`

	r := bmecat.NewReader(strings.NewReader(doc))
	v, err := r.DetectVersion()
	if err != nil {
		panic(err)
	}
	fmt.Printf("version %s\n", v)
	// Output:
	// version 1.2
}

// ExampleWithMaxElementBytes reads a catalog with a tighter limit on one
// product than the default and tells an oversized product from other errors.
func ExampleWithMaxElementBytes() {
	doc := `<BMECAT version="2005"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE>` +
		`<CATALOG_ID>CAT1</CATALOG_ID><CATALOG_VERSION>1.0</CATALOG_VERSION>` +
		`<CATALOG_NAME>Keywords</CATALOG_NAME></CATALOG></HEADER><T_NEW_CATALOG><PRODUCT>` +
		`<SUPPLIER_PID>1000</SUPPLIER_PID><PRODUCT_DETAILS>` +
		strings.Repeat("<KEYWORD>widget</KEYWORD>", 50_000) +
		`</PRODUCT_DETAILS></PRODUCT></T_NEW_CATALOG></BMECAT>`

	r := bmecat.NewReader(strings.NewReader(doc), bmecat.WithMaxElementBytes(1<<20))
	err := r.Do(context.Background(), catalogPrinter{})
	if errors.Is(err, bmecat.ErrLimitExceeded) {
		fmt.Println("the catalog has a product larger than 1 MiB")
	}
	// Output:
	// Catalog "Keywords" (BMEcat 2005)
	// the catalog has a product larger than 1 MiB
}

// springCatalog is a neutral CatalogWriter: it supplies the header and streams
// the products. A real implementation would stream from a database or file so
// the whole catalog is never held in memory; here it ranges over a slice.
type springCatalog struct{}

func (springCatalog) Header() *bmecat.Header {
	return &bmecat.Header{
		Catalog: &bmecat.Catalog{
			Language: "deu",
			ID:       "CAT1",
			Version:  "1.0",
			Name:     bmecat.Localized("Spring Catalog"),
		},
		Supplier: &bmecat.Supplier{Name: "SupplyCo"},
	}
}

func (springCatalog) Products(ctx context.Context) (<-chan *bmecat.Product, <-chan error) {
	products := []*bmecat.Product{
		{
			ID:               "1000",
			GTIN:             "1234567890123",
			DescriptionShort: bmecat.Localized("Widget"),
			OrderUnit:        "PCE",
			Prices: []*bmecat.Price{
				{Type: "net_customer", Amount: 9.99, Currency: "EUR"},
			},
		},
	}
	out := make(chan *bmecat.Product)
	errc := make(chan error, 1)
	go func() {
		defer close(out)
		for _, p := range products {
			select {
			case out <- p:
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			}
		}
	}()
	return out, errc
}

// ExampleWriter writes a neutral catalog as BMEcat 2005. The same CatalogWriter
// would produce a 1.2 document with bmecat.WithVersion(bmecat.Version12).
func ExampleWriter() {
	var buf strings.Builder
	w := bmecat.NewWriter(&buf, bmecat.WithVersion(bmecat.Version2005))
	if err := w.Do(context.Background(), springCatalog{}); err != nil {
		panic(err)
	}

	// Read it straight back through the neutral reader to show it round-trips.
	if err := bmecat.NewReader(strings.NewReader(buf.String())).Do(context.Background(), catalogPrinter{}); err != nil {
		panic(err)
	}
	// Output:
	// Catalog "Spring Catalog" (BMEcat 2005)
	// - 1000: Widget (GTIN 1234567890123)
}

// ExampleWriter_writeFunc writes the same catalog with the pull-style WriteFunc:
// the producer streams products by calling yield, with no channels to manage.
// groupPrinter prints the catalog group tree and the groups of each product.
type groupPrinter struct{}

func (groupPrinter) HandleCatalogGroup(g *bmecat.CatalogGroup) error {
	fmt.Printf("group %s: %s\n", g.ID, g.Name.Value())
	return nil
}

func (groupPrinter) HandleProduct(p *bmecat.Product) error {
	fmt.Printf("product %s: groups %v\n", p.ID, p.CatalogGroupIDs)
	return nil
}

// Write a catalog with a tree of catalog groups and a product in one of them.
func ExampleWithCatalogGroupSystem() {
	var buf strings.Builder
	tree := &bmecat.CatalogGroupSystem{Groups: []*bmecat.CatalogGroup{
		{Type: "root", ID: "1", Name: bmecat.Localized("All")},
		{Type: "leaf", ID: "2", Name: bmecat.Localized("Tools"), ParentID: new("1")},
	}}
	w := bmecat.NewWriter(&buf, bmecat.WithCatalogGroupSystem(tree))
	err := w.WriteFunc(context.Background(), nil, func(yield func(*bmecat.Product) error) error {
		return yield(&bmecat.Product{ID: "1000", CatalogGroupIDs: []string{"2"}})
	})
	if err != nil {
		panic(err)
	}

	if err := bmecat.NewReader(strings.NewReader(buf.String())).Do(context.Background(), groupPrinter{}); err != nil {
		panic(err)
	}
	// Output:
	// group 1: All
	// group 2: Tools
	// product 1000: groups [2]
}

func ExampleWriter_writeFunc() {
	header := &bmecat.Header{
		Catalog:  &bmecat.Catalog{Language: "deu", ID: "CAT1", Version: "1.0", Name: bmecat.Localized("Spring Catalog")},
		Supplier: &bmecat.Supplier{Name: "SupplyCo"},
	}
	products := []*bmecat.Product{
		{
			ID:               "1000",
			GTIN:             "1234567890123",
			DescriptionShort: bmecat.Localized("Widget"),
			OrderUnit:        "PCE",
			Prices:           []*bmecat.Price{{Type: "net_customer", Amount: 9.99, Currency: "EUR"}},
		},
	}

	var buf strings.Builder
	w := bmecat.NewWriter(&buf, bmecat.WithVersion(bmecat.Version2005))
	err := w.WriteFunc(context.Background(), header, func(yield func(*bmecat.Product) error) error {
		for _, p := range products {
			if err := yield(p); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(err)
	}

	if err := bmecat.NewReader(strings.NewReader(buf.String())).Do(context.Background(), catalogPrinter{}); err != nil {
		panic(err)
	}
	// Output:
	// Catalog "Spring Catalog" (BMEcat 2005)
	// - 1000: Widget (GTIN 1234567890123)
}

// catalogChecker makes the reader decode every product and drops the result.
type catalogChecker struct{}

func (catalogChecker) HandleProduct(*bmecat.Product) error { return nil }

// Without a ProductHandler, the reader skips the products and does not notice
// the invalid price.
func ExampleReader_Do_check() {
	const doc = `<BMECAT version="1.2"><T_NEW_CATALOG><ARTICLE><SUPPLIER_AID>1</SUPPLIER_AID>
<ARTICLE_PRICE_DETAILS><ARTICLE_PRICE><PRICE_AMOUNT>n/a</PRICE_AMOUNT></ARTICLE_PRICE></ARTICLE_PRICE_DETAILS>
</ARTICLE></T_NEW_CATALOG></BMECAT>`

	err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), catalogChecker{})
	fmt.Println("valid:", err == nil)
	// Output: valid: false
}
