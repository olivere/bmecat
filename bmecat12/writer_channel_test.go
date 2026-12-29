package bmecat12_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/olivere/bmecat/bmecat12"
)

// twoChannelCatalog is a CatalogWriter that manages its channels itself.
type twoChannelCatalog struct {
	funcCatalog
	articles <-chan *bmecat12.Article
	errc     <-chan error
}

func (c twoChannelCatalog) Articles(context.Context) (<-chan *bmecat12.Article, <-chan error) {
	return c.articles, c.errc
}

// TestWriterErrorChannelWithoutError checks that all buffered articles are
// written when the error channel is closed or carries nil.
func TestWriterErrorChannelWithoutError(t *testing.T) {
	const n = 100
	for _, name := range []string{"closed", "nil"} {
		articles := make(chan *bmecat12.Article, n)
		for range n {
			articles <- &bmecat12.Article{SupplierAID: "1"}
		}
		close(articles)
		errc := make(chan error, 1)
		if name == "nil" {
			errc <- nil
		}
		close(errc)

		var buf bytes.Buffer
		if err := bmecat12.NewWriter(&buf).Do(context.Background(), twoChannelCatalog{articles: articles, errc: errc}); err != nil {
			t.Fatal(err)
		}
		if have := strings.Count(buf.String(), "<SUPPLIER_AID>"); have != n {
			t.Errorf("%s: want %d articles, have %d", name, n, have)
		}
	}
}

// TestWriterErrorBeforeClose checks that an error sent before the articles
// channel is closed is never lost.
func TestWriterErrorBeforeClose(t *testing.T) {
	want := errors.New("produce failed")
	for range 100 {
		articles, errc := make(chan *bmecat12.Article), make(chan error, 1)
		errc <- want
		close(articles)
		if err := bmecat12.NewWriter(io.Discard).Do(context.Background(), twoChannelCatalog{articles: articles, errc: errc}); !errors.Is(err, want) {
			t.Fatalf("want %v, have %v", want, err)
		}
	}
}
