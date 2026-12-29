package bmecat_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// closingCatalogWriter buffers its products and closes both channels when it is
// done, as producers commonly do with defer.
type closingCatalogWriter struct{ n int }

func (closingCatalogWriter) Header() *bmecat.Header { return fullHeader() }

func (c closingCatalogWriter) Products(ctx context.Context) (<-chan *bmecat.Product, <-chan error) {
	out, errc := make(chan *bmecat.Product, 100), make(chan error, 1)
	go func() {
		defer close(errc)
		defer close(out)
		for range c.n {
			select {
			case out <- &bmecat.Product{ID: "1"}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, errc
}

// TestWriteClosedErrorChannel checks that closing the error channel does not
// cut off the products that are still buffered.
func TestWriteClosedErrorChannel(t *testing.T) {
	const n = 500
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		for range 20 {
			var buf bytes.Buffer
			if err := bmecat.NewWriter(&buf, bmecat.WithVersion(version)).Do(context.Background(), closingCatalogWriter{n}); err != nil {
				t.Fatal(err)
			}
			if have := strings.Count(buf.String(), "<SUPPLIER_AID>") + strings.Count(buf.String(), "<SUPPLIER_PID>"); have != n {
				t.Fatalf("%v: want %d products, have %d", version, n, have)
			}
		}
	}
}

// TestWriteInvalidUDXName checks that a UDX name cannot add elements to the
// document.
func TestWriteInvalidUDXName(t *testing.T) {
	p := &bmecat.Product{ID: "1", UDX: []*bmecat.UDXField{{Name: "A><B", Value: "v"}}}
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		cw := &sliceCatalogWriter{header: fullHeader(), products: []*bmecat.Product{p}}
		err := bmecat.NewWriter(io.Discard, bmecat.WithVersion(version)).Do(context.Background(), cw)
		if err == nil || !strings.Contains(err.Error(), "invalid UDX field name") {
			t.Errorf("%v: have %v", version, err)
		}
	}
}
