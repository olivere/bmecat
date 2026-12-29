package bmecat2005_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat2005"
)

// twoChannelCatalog is a CatalogWriter that manages its channels itself.
type twoChannelCatalog struct {
	funcCatalog
	products <-chan *bmecat2005.Product
	errc     <-chan error
}

func (c twoChannelCatalog) Products(context.Context) (<-chan *bmecat2005.Product, <-chan error) {
	return c.products, c.errc
}

// TestWriterErrorChannelWithoutError checks that all buffered products are
// written when the error channel is closed or carries nil.
func TestWriterErrorChannelWithoutError(t *testing.T) {
	const n = 100
	for _, name := range []string{"closed", "nil"} {
		products := make(chan *bmecat2005.Product, n)
		for range n {
			products <- &bmecat2005.Product{SupplierPID: "1"}
		}
		close(products)
		errc := make(chan error, 1)
		if name == "nil" {
			errc <- nil
		}
		close(errc)

		var buf bytes.Buffer
		if err := bmecat2005.NewWriter(&buf).Do(context.Background(), twoChannelCatalog{products: products, errc: errc}); err != nil {
			t.Fatal(err)
		}
		if have := strings.Count(buf.String(), "<SUPPLIER_PID>"); have != n {
			t.Errorf("%s: want %d products, have %d", name, n, have)
		}
	}
}

// TestWriterErrorBeforeClose checks that an error sent before the products
// channel is closed is never lost.
func TestWriterErrorBeforeClose(t *testing.T) {
	want := errors.New("produce failed")
	for range 100 {
		products, errc := make(chan *bmecat2005.Product), make(chan error, 1)
		errc <- want
		close(products)
		if err := bmecat2005.NewWriter(io.Discard).Do(context.Background(), twoChannelCatalog{products: products, errc: errc}); !errors.Is(err, want) {
			t.Fatalf("want %v, have %v", want, err)
		}
	}
}
