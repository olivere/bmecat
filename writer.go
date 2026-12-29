package bmecat

import (
	"context"
	"io"

	"github.com/olivere/bmecat/bmecat12"
	"github.com/olivere/bmecat/bmecat2005"
)

// CatalogWriter is the neutral source of a catalog to write. It mirrors the
// CatalogWriter interfaces of the bmecat12 and bmecat2005 packages, but deals
// in the version-neutral types: a caller implements it once and Writer emits
// either supported version.
//
// Products streams the catalog's products and is the reason writing is
// memory-flat: Writer converts and encodes each product as it arrives, so even
// a catalog of millions of products is never held in memory at once.
//
// The implementation returns a products channel and an error channel. It must:
//
//   - close the products channel when all products have been sent;
//   - to report a failure, send a single non-nil error on the error channel
//     (which must be buffered, e.g. make(chan error, 1)) before closing the
//     products channel, then stop;
//   - select on ctx.Done() while sending, so a canceled context (Writer cancels
//     it when Do returns) unblocks the producer instead of leaking it.
//
// The implementation may also close the error channel. That alone does not end
// the write; only closing the products channel does.
//
// Sending more than one error, or sending the error only after closing the
// products channel, is a contract violation and may cause the error to be lost.
//
// The context passed to Products lives only as long as Writer.Do runs: Do
// cancels it when it returns, also after a success. Do not use it for anything
// that must outlive Do. A database transaction begun with it is rolled back
// unless it is committed before Do returns; begin it with your own context
// instead, which Do never cancels.
//
// This channel contract is the low-level API. Most callers should prefer
// Writer.WriteFunc, a pull-style producer that keeps the streaming property but
// removes the channel bookkeeping entirely.
type CatalogWriter interface {
	// Header returns the catalog header, or nil to omit the HEADER element.
	Header() *Header
	// Products streams the catalog's products. See the type comment for the
	// channel contract.
	Products(ctx context.Context) (<-chan *Product, <-chan error)
}

// Writer writes a neutral catalog (CatalogWriter) as a BMEcat document of a
// chosen version. It is the streaming, write-path counterpart of Reader: a
// caller assembles the neutral types once, picks a target version with
// WithVersion, and Writer emits a valid BMEcat 1.2 or 2005 document, converting
// the neutral model to the version-specific one at the boundary.
//
// Because the neutral model exposes only the fields 1.2 and 2005 have in common,
// the output carries those common fields; version-specific fidelity (e.g. 2005
// PRODUCT_LOGISTIC_DETAILS) requires the bmecat12 / bmecat2005 packages
// directly.
//
// Catalog groups come from two places: WithCatalogGroupSystem sets the tree,
// and Product.CatalogGroupIDs links a product to its groups. BMEcat stores
// these links behind the last product, so the writer remembers them while the
// products stream through: the product ID and a few bytes per group, some
// 20 MiB for a million products. Products without groups take nothing.
type Writer struct {
	w              io.Writer
	version        Version
	transaction    Transaction
	prevVersion    int
	indent         string
	classification *ClassificationSystem
	catalogGroups  *CatalogGroupSystem
	mappings       func(yield func(*CatalogGroupMapping) error) error
	progress       WriteProgress
}

// NewWriter creates a Writer over w. By default it emits BMEcat 1.2 with a
// T_NEW_CATALOG transaction and two-space indentation; override with
// WithVersion, WithTransaction, WithPreviousVersion, WithIndent,
// WithClassificationSystem, WithCatalogGroupSystem, WithCatalogGroupMappings
// and WithProgress.
func NewWriter(w io.Writer, options ...WriterOption) *Writer {
	writer := &Writer{
		w:           w,
		version:     Version12,
		transaction: NewCatalog,
		indent:      "  ",
	}
	for _, o := range options {
		o(writer)
	}
	return writer
}

// WriterOption is the signature of options to pass into NewWriter.
type WriterOption func(*Writer)

// WithVersion selects the BMEcat version to emit. It defaults to Version12.
func WithVersion(v Version) WriterOption {
	return func(w *Writer) {
		w.version = v
	}
}

// WithTransaction selects the document-level transaction to emit. It defaults
// to NewCatalog.
func WithTransaction(t Transaction) WriterOption {
	return func(w *Writer) {
		w.transaction = t
	}
}

// WithPreviousVersion sets the prev_version attribute written on update
// transactions (T_UPDATE_PRODUCTS / T_UPDATE_PRICES). It is ignored for
// NewCatalog.
func WithPreviousVersion(v int) WriterOption {
	return func(w *Writer) {
		w.prevVersion = v
	}
}

// WithIndent sets the indentation of the emitted XML. It defaults to two
// spaces; pass the empty string to disable indentation.
func WithIndent(indent string) WriterOption {
	return func(w *Writer) {
		w.indent = indent
	}
}

// WriteProgress is the signature of the progress callback while writing. It
// receives the number of products written so far.
type WriteProgress func(written int)

// WithProgress sets a callback the writer invokes after each product it writes,
// for Do and WriteFunc alike. It runs on the goroutine that called Do or
// WriteFunc.
func WithProgress(f WriteProgress) WriterOption {
	return func(w *Writer) {
		w.progress = f
	}
}

// WithClassificationSystem sets the CLASSIFICATION_SYSTEM the writer emits
// before the product stream. It is emitted only for a NewCatalog transaction,
// and a nil or blank (no groups) system is omitted, mirroring the bmecat12 /
// bmecat2005 writers. Because it is supplied as configuration rather than over
// the product channel, it works the same way for Do and WriteFunc.
func WithClassificationSystem(cs *ClassificationSystem) WriterOption {
	return func(w *Writer) {
		w.classification = cs
	}
}

// WithCatalogGroupSystem sets the CATALOG_GROUP_SYSTEM, the navigation tree
// that Product.CatalogGroupIDs refers to. The writer emits it before the
// products of a NewCatalog transaction, and the product-to-group mappings
// behind them. An update carries no tree. A nil or blank (no groups) system is
// omitted, and so are then the mappings of a new catalog, which would point
// nowhere.
func WithCatalogGroupSystem(cs *CatalogGroupSystem) WriterOption {
	return func(w *Writer) {
		w.catalogGroups = cs
	}
}

// WithCatalogGroupMappings sets the producer of product-to-group mappings for
// products the document does not contain, so that an update can move a product
// between groups without repeating it. For the products in the document, use
// Product.CatalogGroupIDs and Product.RemovedCatalogGroupIDs:
//
//	bmecat.WithCatalogGroupMappings(func(yield func(*bmecat.CatalogGroupMapping) error) error {
//		for _, m := range moved {
//			if err := yield(&bmecat.CatalogGroupMapping{ProductID: m.Product, CatalogGroupID: m.From, Mode: "delete"}); err != nil {
//				return err
//			}
//			if err := yield(&bmecat.CatalogGroupMapping{ProductID: m.Product, CatalogGroupID: m.To}); err != nil {
//				return err
//			}
//		}
//		return nil
//	})
//
// The writer calls produce once, behind the last product and its mappings, and
// writes each mapping as it is yielded. An error from produce stops the write
// and is returned. A nil mapping is skipped. As for the products, a new catalog
// has mappings only together with a tree (see WithCatalogGroupSystem) and a
// price update has none; produce is not called then. BMEcat requires at least
// one product in every document, which the writer does not check.
func WithCatalogGroupMappings(produce func(yield func(*CatalogGroupMapping) error) error) WriterOption {
	return func(w *Writer) {
		w.mappings = produce
	}
}

// eachMapping calls f for every mapping of WithCatalogGroupMappings.
func (w *Writer) eachMapping(f func(product, group, mode string) error) error {
	if w.mappings == nil {
		return nil
	}
	return w.mappings(func(m *CatalogGroupMapping) error {
		if m == nil {
			return nil
		}
		return f(m.ProductID, m.CatalogGroupID, m.Mode)
	})
}

// writesCatalogGroupMaps reports whether the document carries the mappings of
// the products: in a new catalog only next to the tree, in a product update
// always, in a price update never.
func (w *Writer) writesCatalogGroupMaps() bool {
	switch w.transaction {
	case UpdateProducts:
		return true
	case UpdatePrices:
		return false
	default:
		return !w.catalogGroups.IsBlank()
	}
}

// Do writes the neutral catalog as a BMEcat document of the configured version.
// It streams products from cw.Products and returns the first error encountered,
// from the producer or from encoding.
//
// Canceling ctx stops the write. Products gets a context derived from ctx,
// which Do cancels when it returns; see CatalogWriter.
func (w *Writer) Do(ctx context.Context, cw CatalogWriter) error {
	// A cancelable context bounds the producer and the conversion bridge: if Do
	// returns early (e.g. an encoding error), canceling unblocks them so no
	// goroutine is left waiting on a send.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	switch w.version {
	case Version2005:
		return w.writeV2005(ctx, cw)
	default:
		return w.writeV12(ctx, cw)
	}
}

// WriteFunc writes a neutral catalog using a pull-style producer instead of the
// channel pair CatalogWriter requires. It is the ergonomic default for the
// write path: produce is called once and streams products by calling yield once
// per product, mirroring the range-over-func iterators in iter.Seq.
//
// yield forwards the product downstream and returns the first downstream error —
// an encoding failure or a canceled context — so the producer can stop early:
//
//	err := w.WriteFunc(ctx, header, func(yield func(*bmecat.Product) error) error {
//		for rows.Next() {
//			if err := yield(buildProduct(rows)); err != nil {
//				return err // downstream failed; stop producing
//			}
//		}
//		return rows.Err()
//	})
//
// Returning a non-nil error from produce — whether from yield or the producer
// itself, such as rows.Err — stops the write and is returned from WriteFunc.
// A nil product is skipped. There are no channels to buffer, no error-ordering
// rules, and no goroutine for the caller to manage; the streaming, memory-flat
// property of Do is preserved.
func (w *Writer) WriteFunc(ctx context.Context, header *Header, produce func(yield func(*Product) error) error) error {
	return w.Do(ctx, &funcCatalogWriter{header: header, produce: produce})
}

// funcCatalogWriter adapts a pull-style producer to the channel-based
// CatalogWriter contract, confining the channel bookkeeping (buffered error
// channel, error-before-close ordering, ctx.Done select) to one place.
type funcCatalogWriter struct {
	header  *Header
	produce func(yield func(*Product) error) error
}

func (c *funcCatalogWriter) Header() *Header { return c.header }

func (c *funcCatalogWriter) Products(ctx context.Context) (<-chan *Product, <-chan error) {
	out := make(chan *Product)
	errc := make(chan error, 1)
	go func() {
		yield := func(p *Product) error {
			if p == nil {
				return nil
			}
			select {
			case out <- p:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		// On error, errc receives it and out is left open: Do's product loop
		// returns via the error channel, and leaving out open keeps a clean EOF
		// from racing the error in that select. out is closed only on clean
		// completion, when no error is sent.
		if err := c.produce(yield); err != nil {
			errc <- err
			return
		}
		close(out)
	}()
	return out, errc
}

func (w *Writer) writeV12(ctx context.Context, cw CatalogWriter) error {
	adapter := &v12CatalogWriter{
		tx:             transactionToV12(w.transaction),
		prevVersion:    w.prevVersion,
		neutral:        cw,
		classification: w.classification,
	}
	opts := []bmecat12.WriterOption{bmecat12.WithIndent(w.indent)}
	if w.writesCatalogGroupMaps() {
		adapter.maps = newMappingLog(w.transaction)
		opts = append(opts,
			bmecat12.WithCatalogGroupSystem(neutralCatalogGroupSystemToV12(w.catalogGroups, adapter.Language())),
			bmecat12.WithCatalogGroupMappings(func(yield func(*bmecat12.ArticleToCatalogGroupMap) error) error {
				write := func(product, group, mode string) error {
					return yield(&bmecat12.ArticleToCatalogGroupMap{Mode: mode, ArticleID: product, CatalogGroupID: group})
				}
				if err := adapter.maps.each(write); err != nil {
					return err
				}
				return w.eachMapping(write)
			}))
	}
	if w.progress != nil {
		opts = append(opts, bmecat12.WithProgress(bmecat12.WriteProgress(w.progress)))
	}
	return bmecat12.NewWriter(w.w, opts...).Do(ctx, adapter)
}

func (w *Writer) writeV2005(ctx context.Context, cw CatalogWriter) error {
	adapter := &v2005CatalogWriter{
		tx:             transactionToV2005(w.transaction),
		prevVersion:    w.prevVersion,
		neutral:        cw,
		classification: w.classification,
	}
	opts := []bmecat2005.WriterOption{bmecat2005.WithIndent(w.indent)}
	if w.writesCatalogGroupMaps() {
		adapter.maps = newMappingLog(w.transaction)
		opts = append(opts,
			bmecat2005.WithCatalogGroupSystem(neutralCatalogGroupSystemToV2005(w.catalogGroups)),
			bmecat2005.WithCatalogGroupMappings(func(yield func(*bmecat2005.ProductToCatalogGroupMap) error) error {
				write := func(product, group, mode string) error {
					return yield(&bmecat2005.ProductToCatalogGroupMap{Mode: mode, ProductID: product, CatalogGroupID: group})
				}
				if err := adapter.maps.each(write); err != nil {
					return err
				}
				return w.eachMapping(write)
			}))
	}
	if w.progress != nil {
		opts = append(opts, bmecat2005.WithProgress(bmecat2005.WriteProgress(w.progress)))
	}
	return bmecat2005.NewWriter(w.w, opts...).Do(ctx, adapter)
}

// dailyPriceString renders a neutral PriceDetails.IsDailyPrice flag onto the
// DAILY_PRICE element value, returning "" (omitted) when the flag is unset.
func dailyPriceString(daily bool) string {
	if daily {
		return "true"
	}
	return ""
}
