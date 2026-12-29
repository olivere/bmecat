package bmecat_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// mappingHandler records the products and the mappings without a product.
type mappingHandler struct {
	groupsAndProducts
	mappings []bmecat.CatalogGroupMapping
	err      error
}

func (h *mappingHandler) HandleCatalogGroupMapping(m *bmecat.CatalogGroupMapping) error {
	h.mappings = append(h.mappings, *m)
	return h.err
}

func produceMappings(mappings ...*bmecat.CatalogGroupMapping) bmecat.WriterOption {
	return bmecat.WithCatalogGroupMappings(func(yield func(*bmecat.CatalogGroupMapping) error) error {
		for _, m := range mappings {
			if err := yield(m); err != nil {
				return err
			}
		}
		return nil
	})
}

// TestCatalogGroupMappingsRoundTrip writes mappings of products inside and
// outside the document and reads back which is which.
func TestCatalogGroupMappingsRoundTrip(t *testing.T) {
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		for _, tx := range []bmecat.Transaction{bmecat.NewCatalog, bmecat.UpdateProducts, bmecat.UpdatePrices} {
			t.Run(version.String()+"/"+tx.String(), func(t *testing.T) {
				added, removed := fullProduct(), fullProduct()
				added.ID, added.CatalogGroupIDs, added.RemovedCatalogGroupIDs = "added", []string{"2"}, nil
				removed.ID, removed.CatalogGroupIDs, removed.RemovedCatalogGroupIDs = "removed", nil, []string{"2"}
				mappings := []*bmecat.CatalogGroupMapping{
					{ProductID: "A&B", CatalogGroupID: "3"},
					nil,
					{ProductID: "A&B", CatalogGroupID: "2", Mode: "new"},
				}
				want := []bmecat.CatalogGroupMapping{
					{ProductID: "A&B", CatalogGroupID: "3"},
					{ProductID: "A&B", CatalogGroupID: "2"},
				}
				switch tx {
				case bmecat.UpdateProducts:
					added.Mode, removed.Mode = "update", "update"
					mappings = append(mappings, &bmecat.CatalogGroupMapping{ProductID: "C", CatalogGroupID: "2", Mode: "delete"})
					want[0].Mode, want[1].Mode = "new", "new"
					want = append(want, *mappings[3])
				case bmecat.UpdatePrices:
					want = nil
				}
				var buf bytes.Buffer
				err := bmecat.NewWriter(&buf, bmecat.WithVersion(version), bmecat.WithTransaction(tx),
					bmecat.WithCatalogGroupSystem(fullCatalogGroupSystem()), produceMappings(mappings...)).
					Do(context.Background(), &sliceCatalogWriter{header: fullHeader(), products: []*bmecat.Product{added, removed}})
				if err != nil {
					t.Fatal(err)
				}
				var got mappingHandler
				if err := bmecat.NewReader(bytes.NewReader(buf.Bytes())).Do(context.Background(), &got); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(want, got.mappings) {
					t.Errorf("want mappings %+v, have %+v", want, got.mappings)
				}
				if len(got.products) != 2 {
					t.Errorf("want 2 products, have %d", len(got.products))
				}
			})
		}
	}
}

// TestWriteCatalogGroupMappingsErrors checks the mappings the writer rejects
// or does not ask for.
func TestWriteCatalogGroupMappingsErrors(t *testing.T) {
	errProduce := errors.New("produce failed")
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		write := func(opts ...bmecat.WriterOption) error {
			return bmecat.NewWriter(io.Discard, append(opts, bmecat.WithVersion(version))...).
				Do(context.Background(), &sliceCatalogWriter{header: fullHeader(), products: []*bmecat.Product{fullProduct()}})
		}
		fail := bmecat.WithCatalogGroupMappings(func(func(*bmecat.CatalogGroupMapping) error) error { return errProduce })
		if err := write(fail, bmecat.WithTransaction(bmecat.UpdateProducts)); !errors.Is(err, errProduce) {
			t.Errorf("%v: want the producer's error, have %v", version, err)
		}
		if err := write(fail); err != nil {
			t.Errorf("%v: new catalog without a tree: %v", version, err)
		}
		del := produceMappings(&bmecat.CatalogGroupMapping{ProductID: "1", CatalogGroupID: "2", Mode: "delete"})
		if err := write(del, bmecat.WithCatalogGroupSystem(fullCatalogGroupSystem())); err == nil {
			t.Errorf("%v: want an error for a deletion in a new catalog", version)
		}
	}
}

// TestReadCatalogGroupMappingErrors checks what a handler for mappings gets
// along with the group systems, and how its error stops the Reader.
func TestReadCatalogGroupMappingErrors(t *testing.T) {
	for _, version := range []string{"1.2", "2005"} {
		doc := strings.Replace(passDoc(version, ""), "ID>2</", "ID>gone</", 1) // product 2, not its mapping
		h := &mappingHandler{}
		both := struct {
			*mappingHandler
			*systemHandler
		}{h, &systemHandler{}}
		if err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), both); err != nil {
			t.Fatal(err)
		}
		if want := []bmecat.CatalogGroupMapping{{ProductID: "2", CatalogGroupID: "G"}}; !slices.Equal(want, h.mappings) {
			t.Errorf("%s: want %+v, have %+v", version, want, h.mappings)
		}
		h = &mappingHandler{err: fmt.Errorf("stop")}
		if err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), h); !errors.Is(err, h.err) {
			t.Errorf("%s: want the handler's error, have %v", version, err)
		}
	}
}
