package bmecat12

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"io"
)

type Transaction byte

const (
	NewCatalog Transaction = iota
	UpdateProducts
	UpdatePrices
)

func (t Transaction) String() string {
	switch t {
	default:
		return "T_NEW_CATALOG"
	case UpdateProducts:
		return "T_UPDATE_PRODUCTS"
	case UpdatePrices:
		return "T_UPDATE_PRICES"
	}
}

// dtd returns the SYSTEM identifier of the DTD for the given transaction, as
// shipped in the official BMEcat 1.2 DTD package (Rev. A). Each of these DTDs
// fixes the namespace that xmlNamespace returns for the same transaction.
func (t Transaction) dtd() string {
	switch t {
	case UpdateProducts:
		return "bmecat_update_products_1_2.dtd"
	case UpdatePrices:
		return "bmecat_update_prices_1_2.dtd"
	default:
		return "bmecat_new_catalog_1_2.dtd"
	}
}

// CatalogWriter specifies the contract that users of Writer have to
// implement to allow writing a BMEcat file.
//
// Implement Articles with the StreamArticles helper to stream articles from a
// pull-style producer and avoid hand-rolling the channel bookkeeping.
//
// An implementation closes the articles channel when it has sent everything. To
// report a failure, it sends the error on the error channel, which must be
// buffered, before it closes the articles channel. It may also close the error
// channel; that alone does not end the write.
//
// The context passed to Articles lives only as long as Writer.Do runs: Do cancels
// it when it returns, also after a success. A producer has to select on
// ctx.Done while it sends, as StreamArticles does, so that it stops when Do ends
// early, for example on a write error. Do not use this context for anything
// that must outlive Do. A database transaction begun with it is rolled back
// unless it is committed before Do returns; begin it with your own context
// instead, which Do never cancels.
type CatalogWriter interface {
	Transaction() Transaction
	PreviousVersion() int
	Header() *Header
	ClassificationSystem() *ClassificationSystem
	Articles(context.Context) (<-chan *Article, <-chan error)
}

// Writer allows writing BMEcat 1.2 catalog files.
type Writer struct {
	w        io.Writer
	progress WriteProgress
	enc      *xml.Encoder

	catalogGroupSystem *CatalogGroupSystem
	catalogGroupMaps   func(yield func(*ArticleToCatalogGroupMap) error) error

	// indent setting for the writer.
	indent string
}

// NewWriter creates a new Writer. It expects an underlying io.Writer
// which essentially gets the XML content. You can also pass additional
// options like WithProgress.
func NewWriter(w io.Writer, options ...WriterOption) *Writer {
	writer := &Writer{w: w, indent: "  "}
	for _, o := range options {
		o(writer)
	}
	return writer
}

// WriterOption is the signature of options to pass into a NewWriter.
type WriterOption func(*Writer)

// WithIndent sets the indentation for writing the XML file. It is set to two spaces by default.
func WithIndent(indent string) WriterOption {
	return func(w *Writer) {
		w.indent = indent
	}
}

// WithCatalogGroupSystem sets the catalog group tree. The Writer emits it
// before the articles of a new catalog and leaves it out of updates, which
// cannot carry one. A nil or blank system is omitted.
func WithCatalogGroupSystem(system *CatalogGroupSystem) WriterOption {
	return func(w *Writer) {
		w.catalogGroupSystem = system
	}
}

// WithCatalogGroupMappings sets the producer of the article-to-group mappings.
// They are part of a new catalog and of an article update; a price update has
// none, and produce is not called for it.
//
// The Writer calls produce once, after the last article, and encodes each
// mapping as it is yielded. So produce can stream the mappings from a
// database, or yield what was collected while the articles were written:
//
//	bmecat12.WithCatalogGroupMappings(func(yield func(*bmecat12.ArticleToCatalogGroupMap) error) error {
//		for rows.Next() {
//			if err := yield(buildMapping(rows)); err != nil {
//				return err // writing failed or ctx canceled; stop producing
//			}
//		}
//		return rows.Err()
//	})
//
// An error from produce stops the write and is returned by Writer.Do. A nil
// mapping is skipped. See ArticleToCatalogGroupMap.Mode for the modes allowed.
func WithCatalogGroupMappings(produce func(yield func(*ArticleToCatalogGroupMap) error) error) WriterOption {
	return func(w *Writer) {
		w.catalogGroupMaps = produce
	}
}

// WithProgress reports the current number of articles as they are written.
func WithProgress(f WriteProgress) WriterOption {
	return func(w *Writer) {
		w.progress = f
	}
}

// WriteProgress is the signature of the progress callback while writing.
// You can tell the Writer to report progress with the WithProgress option.
type WriteProgress func(written int)

// xmlNamespace returns the XML namespace to use for the output.
func (w *Writer) xmlNamespace(writer CatalogWriter) string {
	switch writer.Transaction() {
	case UpdateProducts:
		return "http://www.bmecat.org/bmecat/1.2/bmecat_update_products"
	case UpdatePrices:
		return "http://www.bmecat.org/bmecat/1.2/bmecat_update_prices"
	default:
		return "http://www.bmecat.org/bmecat/1.2/bmecat_new_catalog"
	}
}

// txStartElement returns the XML StartElement for the BMEcat transaction,
// e.g. "T_NEW_CATALOG".
func (w *Writer) txStartElement(writer CatalogWriter) xml.StartElement {
	tx := writer.Transaction().String()
	attr := []xml.Attr{}
	// Both update transactions carry prev_version; a new catalog does not.
	switch writer.Transaction() {
	case UpdateProducts, UpdatePrices:
		attr = append(attr, xml.Attr{Name: xml.Name{Local: "prev_version"}, Value: fmt.Sprint(writer.PreviousVersion())})
	}
	return xml.StartElement{Name: xml.Name{Local: tx}, Attr: attr}
}

// txEndElement returns the XML EndElement for the BMEcat transaction,
// e.g. "T_NEW_CATALOG".
func (w *Writer) txEndElement(writer CatalogWriter) xml.EndElement {
	return xml.EndElement{Name: xml.Name{Local: writer.Transaction().String()}}
}

// Do writes the BMEcat file.
//
// You must pass a context, which can be canceled to stop writing. Articles gets
// a context derived from it, which Do cancels when it returns, whether it
// succeeded or not. See CatalogWriter for what that means for a producer.
//
// The articles to write are streamed from the CatalogWriter's Articles
// method; once that channel is closed, Do writes the rest of the BMEcat
// file and returns.
func (w *Writer) Do(ctx context.Context, writer CatalogWriter) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	w.enc = xml.NewEncoder(w.w)
	if w.indent != "" {
		w.enc.Indent("", w.indent)
	}
	if err := w.writeLeadIn(writer); err != nil {
		return fmt.Errorf("bmecat/v12: unable to write lead in: %w", err)
	}
	header := writer.Header()
	if header != nil {
		if err := w.enc.Encode(header); err != nil {
			return fmt.Errorf("bmecat/v12: unable to write Header: %w", err)
		}
	}
	tx := writer.Transaction().String()
	if err := w.enc.EncodeToken(w.txStartElement(writer)); err != nil {
		return fmt.Errorf("bmecat/v12: unable to write opening %s: %w", tx, err)
	}

	if writer.Transaction() == NewCatalog {
		// FEATURE_SYSTEM

		// CLASSIFICATION_SYSTEM
		if system := writer.ClassificationSystem(); system != nil {
			if !system.IsBlank() {
				if err := w.enc.Encode(system); err != nil {
					return fmt.Errorf("bmecat/v12: unable to write CLASSIFICATION_SYSTEM: %w", err)
				}
			}
		}

		if !w.catalogGroupSystem.IsBlank() {
			if err := w.enc.Encode(w.catalogGroupSystem); err != nil {
				return fmt.Errorf("bmecat/v12: unable to write CATALOG_GROUP_SYSTEM: %w", err)
			}
		}
	}

	// ARTICLE
	if err := w.writeArticles(ctx, writer); err != nil {
		return fmt.Errorf("bmecat/v12: unable to write ARTICLE: %w", err)
	}

	if writer.Transaction() != UpdatePrices && w.catalogGroupMaps != nil {
		if err := w.writeCatalogGroupMaps(ctx, writer.Transaction()); err != nil {
			return fmt.Errorf("bmecat/v12: unable to write ARTICLE_TO_CATALOGGROUP_MAP: %w", err)
		}
	}

	if err := w.enc.EncodeToken(w.txEndElement(writer)); err != nil {
		return fmt.Errorf("bmecat/v12: unable to write closing %s: %w", tx, err)
	}
	if err := w.writeLeadOut(); err != nil {
		return fmt.Errorf("bmecat/v12: unable to write lead out: %w", err)
	}
	return w.enc.Flush()
}

func (w *Writer) writeLeadIn(writer CatalogWriter) error {
	_, err := fmt.Fprint(w.w, xml.Header)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w.w, "<!DOCTYPE BMECAT SYSTEM %q>\n", writer.Transaction().dtd())
	if err != nil {
		return err
	}
	// <BMECAT version="1.2" xmlns="http://www.bmecat.org/bmecat/1.2/bmecat_new_catalog">
	attr := []xml.Attr{
		{Name: xml.Name{Local: "xmlns"}, Value: w.xmlNamespace(writer)},
		{Name: xml.Name{Local: "version"}, Value: "1.2"},
	}
	t := xml.StartElement{
		Name: xml.Name{Local: "BMECAT"},
		Attr: attr,
	}
	return w.enc.EncodeToken(t)
}

func (w *Writer) writeLeadOut() error {
	return w.enc.EncodeToken(xml.EndElement{Name: xml.Name{Local: "BMECAT"}})
}

func (w *Writer) writeArticles(ctx context.Context, writer CatalogWriter) error {
	articlesCh, errCh := writer.Articles(ctx)
	if articlesCh == nil {
		return nil
	}

	var stop bool
	var written int
	for !stop {
		select {
		case a, ok := <-articlesCh:
			if !ok {
				// The producer may have sent its error just before it closed
				// the channel.
				select {
				case err := <-errCh:
					return err
				default:
				}
				stop = true
				break
			}
			if err := w.writeArticle(a, writer.Transaction()); err != nil {
				return fmt.Errorf("unable to write SUPPLIER_AID %q: %w", a.SupplierAID, err)
			}
			written++
			if w.progress != nil {
				w.progress(written)
			}
		case err := <-errCh:
			if err != nil {
				return err
			}
			// No error, or a closed channel: only articlesCh tells when the
			// producer is done, and it may still hold articles.
			errCh = nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return nil
}

// writeArticle encodes a, for a price update only the parts its DTD allows: the
// ID, the prices and the user-defined extensions, with the mode "update". A nil
// article writes nothing.
func (w *Writer) writeArticle(a *Article, tx Transaction) error {
	if a == nil {
		return nil
	}
	if tx != UpdatePrices {
		return w.enc.Encode(a)
	}
	return w.enc.Encode(&priceUpdate{
		Mode:         "update",
		SupplierAID:  a.SupplierAID,
		PriceDetails: a.PriceDetails,
		UDX:          a.UDX,
	})
}

// priceUpdate is Article as T_UPDATE_PRICES defines it.
type priceUpdate struct {
	XMLName xml.Name `xml:"ARTICLE"`

	Mode         string                 `xml:"mode,attr"`
	SupplierAID  string                 `xml:"SUPPLIER_AID"`
	PriceDetails []*ArticlePriceDetails `xml:"ARTICLE_PRICE_DETAILS"`
	UDX          *UserDefinedExtensions `xml:"USER_DEFINED_EXTENSIONS,omitempty"`
}

// writeCatalogGroupMaps encodes the mappings the producer yields, each with
// the mode attribute the transaction calls for.
func (w *Writer) writeCatalogGroupMaps(ctx context.Context, tx Transaction) error {
	return w.catalogGroupMaps(func(in *ArticleToCatalogGroupMap) error {
		if in == nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		m := *in
		switch {
		case tx == UpdateProducts:
			m.Mode = cmp.Or(m.Mode, "new")
		case m.Mode == "delete":
			return fmt.Errorf("article %q, group %q: a new catalog cannot delete a mapping", m.ArticleID, m.CatalogGroupID)
		default:
			m.Mode = ""
		}
		return w.enc.Encode(&m)
	})
}
