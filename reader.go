package bmecat

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/olivere/bmecat/bmecat12"
	"github.com/olivere/bmecat/bmecat2005"
	"github.com/olivere/bmecat/internal"
)

var (
	// ErrNoBMECAT reports that the input is not a BMEcat document the Reader
	// can identify: it has no BMECAT element, or the element carries neither a
	// version attribute nor a known BMEcat namespace.
	ErrNoBMECAT = errors.New("bmecat: not a BMEcat document")

	// ErrUnsupportedVersion reports that the BMECAT element declares a version
	// other than 1.2 or 2005. The wrapping error names the declared version.
	ErrUnsupportedVersion = errors.New("bmecat: unsupported BMECAT version")

	// ErrLimitExceeded reports that the input exceeds one of the Reader's
	// limits (see WithMaxTokenBytes, WithMaxElementBytes and
	// WithMaxCatalogGroupMapBytes), or that elements nest more than 10,000
	// levels deep. It is the same value as bmecat12.ErrLimitExceeded and
	// bmecat2005.ErrLimitExceeded, so one errors.Is check covers all three
	// readers.
	ErrLimitExceeded = internal.ErrLimitExceeded
)

const (
	// DefaultMaxTokenBytes is the limit on one XML token unless
	// WithMaxTokenBytes sets another: 8 MiB.
	DefaultMaxTokenBytes = internal.DefaultMaxTokenBytes

	// DefaultMaxElementBytes is the limit on one decoded element unless
	// WithMaxElementBytes sets another: 8 MiB.
	DefaultMaxElementBytes = internal.DefaultMaxElementBytes

	// DefaultMaxCatalogGroupMapBytes is the limit on the product-to-group
	// mappings unless WithMaxCatalogGroupMapBytes sets another: 512 MiB.
	DefaultMaxCatalogGroupMapBytes = internal.DefaultMaxGroupMapBytes
)

// CharsetReaderFunc typedef's the CharsetReader from the Decoder in encoding/xml.
type CharsetReaderFunc func(charset string, input io.Reader) (io.Reader, error)

// Reader reads a BMEcat file of either supported version. It auto-detects the
// version from the root <BMECAT version="…"> element and dispatches to the
// bmecat12 or bmecat2005 reader, normalizing both into the version-neutral
// types in this package.
//
// Do and DetectVersion return errors matching ErrNoBMECAT or
// ErrUnsupportedVersion when the input cannot be identified as a supported
// BMEcat document, so callers can tell those cases from I/O errors with
// errors.Is. Do, DetectVersion and DetectTransaction return an error matching
// ErrLimitExceeded when the input exceeds one of the Reader's limits (see
// WithMaxTokenBytes, WithMaxElementBytes and WithMaxCatalogGroupMapBytes) or
// elements nest more than 10,000 levels deep.
//
// Reader is the recommended entry point. Callers that need raw, version-
// specific fidelity can still use the bmecat12 and bmecat2005 packages
// directly.
type Reader struct {
	r                io.ReadSeeker
	charsetReader    CharsetReaderFunc
	progress         ReaderProgress
	singlePass       bool
	maxTokenBytes    int64
	maxElementBytes  int64
	maxGroupMapBytes int64
}

// NewReader creates a new Reader over r. Options such as WithCharsetReader,
// WithReaderProgress and the limits (WithMaxTokenBytes, WithMaxElementBytes,
// WithMaxCatalogGroupMapBytes) may be passed.
func NewReader(r io.ReadSeeker, options ...ReaderOption) *Reader {
	reader := &Reader{
		r:                r,
		charsetReader:    internal.AutoCharsetReader,
		maxTokenBytes:    DefaultMaxTokenBytes,
		maxElementBytes:  DefaultMaxElementBytes,
		maxGroupMapBytes: DefaultMaxCatalogGroupMapBytes,
	}
	for _, o := range options {
		o(reader)
	}
	return reader
}

// ReaderOption is the signature of options to pass into NewReader.
type ReaderOption func(*Reader)

// WithCharsetReader specifies the charset reader used to decode XML data. It is
// applied both to version detection and to the underlying version reader.
func WithCharsetReader(f CharsetReaderFunc) ReaderOption {
	return func(r *Reader) {
		r.charsetReader = f
	}
}

// ReaderProgress is the signature for reporting progress. It reports the
// current pass of the underlying parser (1 or 2, always 1 with WithSinglePass)
// and the byte offset.
type ReaderProgress func(pass int, offset int64)

// WithReaderProgress specifies a callback invoked periodically as the file is
// read.
func WithReaderProgress(f ReaderProgress) ReaderOption {
	return func(r *Reader) {
		r.progress = f
	}
}

// WithSinglePass makes the Reader read the file once instead of twice, for
// callers that only need the products themselves. It takes about half the
// time, and HandleHeader is called right after the HEADER element was read.
//
// The Reader normally reads the whole file once before it calls any handler,
// to collect what BMEcat stores behind the products. Without that pass:
//
//   - The NumberOf fields of Header are 0.
//   - Product.CatalogGroupIDs is nil, because the product-to-group mappings
//     follow the products.
//   - Malformed XML, a truncated file or an exceeded limit is reported when
//     the Reader gets there, after handlers were called for the elements
//     before it.
//   - Inside an element decoded as a whole, only WithMaxElementBytes applies:
//     neither WithMaxTokenBytes nor the nesting limit is checked there.
func WithSinglePass() ReaderOption {
	return func(r *Reader) {
		r.singlePass = true
	}
}

// WithMaxTokenBytes limits the input bytes of one XML token: a text node,
// comment, CDATA section, processing instruction, directive, or a start tag
// with its attributes. encoding/xml holds a whole token in memory, so the
// limit bounds the memory one token can take. The names and namespace
// declarations encoding/xml keeps for the elements open at one time count
// against the same limit. Every token must fit it, version and transaction
// detection included, except that while the Reader decodes an element as a
// whole (see WithMaxElementBytes) only the element limit applies. The limit
// counts bytes before charset decoding: a single-byte charset such as
// windows-1252 can grow a token up to three times when decoded to UTF-8. A
// start tag made of many small attributes just under the limit takes about
// as much heap as the largest element (see WithMaxElementBytes), some 350 MiB
// at the default.
//
// n == 0 keeps the default, DefaultMaxTokenBytes. A negative n removes the
// limit, for trusted input only.
func WithMaxTokenBytes(n int64) ReaderOption {
	return func(r *Reader) {
		r.maxTokenBytes = cmp.Or(n, DefaultMaxTokenBytes)
	}
}

// WithMaxElementBytes limits the input bytes of one element the Reader
// decodes or skips as a whole: a PRODUCT or ARTICLE, the HEADER, a catalog
// group, a classification group or a product-to-group mapping. The decoded
// element is held in memory until its handler returns, so the limit bounds
// the memory one element can take, including any token inside it.
//
// n == 0 keeps the default, DefaultMaxElementBytes. A negative n removes the
// limit, for trusted input only.
func WithMaxElementBytes(n int64) ReaderOption {
	return func(r *Reader) {
		r.maxElementBytes = cmp.Or(n, DefaultMaxElementBytes)
	}
}

// WithMaxCatalogGroupMapBytes limits the heap the product-to-group mappings
// (ARTICLE_TO_CATALOGGROUP_MAP, PRODUCT_TO_CATALOGGROUP_MAP) of a document
// may take. The Reader collects them before the products to set
// Product.CatalogGroupIDs, so they stay in memory for the whole read. A
// product's first mapping takes its two IDs plus about 250 bytes, each
// further group of the product its group ID plus about 130 bytes, and a
// repeated mapping nothing. These figures assume Go's maps at their worst
// load, so a document usually takes less.
//
// n == 0 keeps the default, DefaultMaxCatalogGroupMapBytes. A negative n
// removes the limit, for trusted input only.
func WithMaxCatalogGroupMapBytes(n int64) ReaderOption {
	return func(r *Reader) {
		r.maxGroupMapBytes = cmp.Or(n, DefaultMaxCatalogGroupMapBytes)
	}
}

// DetectVersion reports the BMEcat version of the document without consuming
// it for the caller: it seeks back to the start before returning.
//
// The error matches ErrNoBMECAT when the input has no identifiable BMECAT
// element, and ErrUnsupportedVersion when it declares a version other than 1.2
// or 2005; test with errors.Is.
func (r *Reader) DetectVersion() (Version, error) {
	if _, err := r.r.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	dec := internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	defer r.r.Seek(0, io.SeekStart)

	for {
		t, err := dec.Token()
		if err == io.EOF {
			return 0, fmt.Errorf("%w: no BMECAT element found", ErrNoBMECAT)
		}
		if err != nil {
			return 0, err
		}
		se, ok := t.(xml.StartElement)
		if !ok || se.Name.Local != "BMECAT" {
			continue
		}
		// Prefer the explicit version attribute.
		for _, attr := range se.Attr {
			if attr.Name.Local == "version" {
				return versionFromString(attr.Value)
			}
		}
		// Fall back to the namespace, which is fixed per version.
		if v, ok := versionFromNamespace(se.Name.Space); ok {
			return v, nil
		}
		return 0, fmt.Errorf("%w: BMECAT element has no recognizable version", ErrNoBMECAT)
	}
}

// DetectTransaction reports the document-level BMEcat transaction without
// consuming the document for the caller: it seeks back to the start before
// returning.
//
// It mirrors DetectVersion and is the cheap, phase-1 way to gate on the
// transaction — for example to reject incremental updates (Transaction.IsUpdate)
// up front, without the full parse that Do performs. The same value is also
// surfaced on Header.Transaction during Do.
//
// The error matches ErrNoBMECAT when the input has no BMECAT element.
func (r *Reader) DetectTransaction() (Transaction, error) {
	if _, err := r.r.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	dec := internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	defer r.r.Seek(0, io.SeekStart)

	var inBMECAT bool
	for {
		t, err := dec.Token()
		if err == io.EOF {
			if !inBMECAT {
				return 0, fmt.Errorf("%w: no BMECAT element found", ErrNoBMECAT)
			}
			return 0, fmt.Errorf("bmecat: no transaction element found")
		}
		if err != nil {
			return 0, err
		}
		se, ok := t.(xml.StartElement)
		if !ok {
			continue
		}
		if !inBMECAT {
			if se.Name.Local == "BMECAT" {
				inBMECAT = true
			}
			continue
		}
		// The transaction element is the first non-HEADER child of BMECAT.
		if tx, ok := transactionFromElement(se.Name.Local); ok {
			return tx, nil
		}
		// Skip other children (e.g. HEADER) without descending into them.
		if err := dec.Skip(se.Name.Local); err != nil {
			return 0, err
		}
	}
}

func versionFromString(value string) (Version, error) {
	switch {
	case strings.HasPrefix(value, "1.2"):
		return Version12, nil
	case strings.HasPrefix(value, "2005"):
		return Version2005, nil
	default:
		return 0, fmt.Errorf("%w %q", ErrUnsupportedVersion, value)
	}
}

func versionFromNamespace(ns string) (Version, bool) {
	switch {
	case strings.Contains(ns, "/bmecat/1.2"):
		return Version12, true
	case strings.Contains(ns, "/bmecat/2005"):
		return Version2005, true
	default:
		return 0, false
	}
}

// Do reads the BMEcat file, detecting its version and dispatching to the
// matching version reader. The handler may implement any combination of
// HeaderHandler, CatalogGroupHandler, ClassificationGroupHandler,
// ProductHandler and CompletionHandler. Do returns an error without reading
// when the handler implements none of them.
func (r *Reader) Do(ctx context.Context, handler any) error {
	if !isHandler(handler) {
		return fmt.Errorf("bmecat: handler %T implements none of HeaderHandler, ProductHandler, CatalogGroupHandler, ClassificationGroupHandler or CompletionHandler", handler)
	}
	version, err := r.DetectVersion()
	if err != nil {
		return err
	}
	transaction, err := r.DetectTransaction()
	if err != nil {
		return err
	}

	switch version {
	case Version2005:
		return r.do2005(ctx, handler, transaction)
	default:
		return r.do12(ctx, handler, transaction)
	}
}

func (r *Reader) do12(ctx context.Context, handler any, transaction Transaction) error {
	opts := []bmecat12.ReaderOption{
		bmecat12.WithCharsetReader(bmecat12.CharsetReaderFunc(r.charsetReader)),
		bmecat12.WithMaxTokenBytes(r.maxTokenBytes),
		bmecat12.WithMaxElementBytes(r.maxElementBytes),
		bmecat12.WithMaxCatalogGroupMapBytes(r.maxGroupMapBytes),
	}
	if r.progress != nil {
		opts = append(opts, bmecat12.WithReaderProgress(bmecat12.ReaderProgress(r.progress)))
	}
	if r.singlePass {
		opts = append(opts, bmecat12.WithSinglePass())
	}
	return bmecat12.NewReader(r.r, opts...).Do(ctx, newV12Adapter(handler, transaction))
}

func (r *Reader) do2005(ctx context.Context, handler any, transaction Transaction) error {
	opts := []bmecat2005.ReaderOption{
		bmecat2005.WithCharsetReader(bmecat2005.CharsetReaderFunc(r.charsetReader)),
		bmecat2005.WithMaxTokenBytes(r.maxTokenBytes),
		bmecat2005.WithMaxElementBytes(r.maxElementBytes),
		bmecat2005.WithMaxCatalogGroupMapBytes(r.maxGroupMapBytes),
	}
	if r.progress != nil {
		opts = append(opts, bmecat2005.WithReaderProgress(bmecat2005.ReaderProgress(r.progress)))
	}
	if r.singlePass {
		opts = append(opts, bmecat2005.WithSinglePass())
	}
	return bmecat2005.NewReader(r.r, opts...).Do(ctx, newV2005Adapter(handler, transaction))
}

// isHandler reports whether handler implements at least one of the neutral
// handler interfaces that the adapters dispatch to.
func isHandler(handler any) bool {
	switch handler.(type) {
	case HeaderHandler, ProductHandler, CatalogGroupHandler, ClassificationGroupHandler, CompletionHandler:
		return true
	default:
		return false
	}
}
