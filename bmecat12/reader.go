package bmecat12

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"time"

	"golang.org/x/time/rate"

	"github.com/olivere/bmecat/internal"
)

// HeaderHandler specifies the interface for a handler that wants to
// get notified when the BMEcat HEADER data were read.
type HeaderHandler interface {
	// HandleHeader, when implemented by a handler, is called when the
	// Reader passed the BMEcat HEADER element.
	//
	// HandleHeader may return io.EOF to stop the Reader from continueing
	// to read. Any other error will also stop the Reader, and the error
	// is passed to the caller of the Reader's Do method.
	HandleHeader(*Header) error
}

// CatalogGroupHandler, if implemented by a handler, is called whenever
// the Reader passed a CATALOG_STRUCTURE element with a category.
type CatalogGroupHandler interface {
	HandleCatalogGroup(*CatalogGroup) error
}

// ClassificationGroupHandler, if implemented by a handler, is called whenever
// the Reader passed a CLASSIFICATION_GROUP element with a category.
type ClassificationGroupHandler interface {
	HandleClassificationGroup(*ClassificationGroup) error
}

// ArticleHandler, if implemented by a handler, is called whenever
// the Reader passed an ARTICLE element with a product.
type ArticleHandler interface {
	HandleArticle(*Article) error
}

// CompletionHandler, if implemented by a handler, is called once when
// the Reader is done parsing the BMEcat document.
type CompletionHandler interface {
	HandleComplete()
}

// CharsetReaderFunc typedef's the CharsetReader from the Decoder in encoding/xml.
type CharsetReaderFunc func(charset string, input io.Reader) (io.Reader, error)

// Reader reads a BMEcat 1.2 file.
type Reader struct {
	r                io.ReadSeeker
	charsetReader    CharsetReaderFunc
	progress         ReaderProgress
	singlePass       bool
	maxTokenBytes    int64
	maxElementBytes  int64
	maxGroupMapBytes int64
}

// NewReader creates a new Reader. It expects an underlying io.ReadSeeker
// which essentially gets the XML content. You can also pass additional
// options like WithReaderProgress.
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

// ReaderOption is the signature of options to pass into a NewReader.
type ReaderOption func(*Reader)

// WithCharsetReader specifies the charset reader to decode XML data.
func WithCharsetReader(f CharsetReaderFunc) ReaderOption {
	return func(r *Reader) {
		r.charsetReader = f
	}
}

// ReaderProgress is the signature for reporting progress.
// When set via WithReaderProgress, it returns the current pass of the
// parser (1 or 2, always 1 with WithSinglePass) and the current byte offset
// into the XML file.
type ReaderProgress func(pass int, offset int64)

// WithReaderProgress specifies a callback that is invoked periodically to
// report progress as the BMEcat file is read.
func WithReaderProgress(f ReaderProgress) ReaderOption {
	return func(r *Reader) {
		r.progress = f
	}
}

// WithSinglePass makes the Reader read the file once instead of twice, for
// callers that only need the articles themselves. It takes about half the time,
// and HandleHeader is called right after the HEADER element was read.
//
// The Reader normally reads the whole file once before it calls any handler,
// to collect what BMEcat stores behind the articles. Without that pass:
//
//   - The NumberOf fields of Header are 0.
//   - Article.CatalogGroupIDs is nil, because ARTICLE_TO_CATALOGGROUP_MAP
//     follows the articles.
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

// ErrLimitExceeded reports that the input exceeds one of the Reader's
// limits (see WithMaxTokenBytes, WithMaxElementBytes and
// WithMaxCatalogGroupMapBytes), or that elements nest more than 10,000
// levels deep. Do returns an error matching it with errors.Is. It is the
// same value as bmecat.ErrLimitExceeded and bmecat2005.ErrLimitExceeded.
var ErrLimitExceeded = internal.ErrLimitExceeded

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

// WithMaxTokenBytes limits the input bytes of one XML token: a text node,
// comment, CDATA section, processing instruction, directive, or a start tag
// with its attributes. encoding/xml holds a whole token in memory, so the
// limit bounds the memory one token can take. The names and namespace
// declarations encoding/xml keeps for the elements open at one time count
// against the same limit. Every token must fit it, except that while the
// Reader decodes an element as a whole (see WithMaxElementBytes) only the
// element limit applies. The limit counts bytes before charset decoding: a
// single-byte charset such as windows-1252 can grow a token up to three
// times when decoded to UTF-8. A start tag made of many small attributes
// just under the limit takes about as much heap as the largest element (see
// WithMaxElementBytes), some 350 MiB at the default.
//
// n == 0 keeps the default, DefaultMaxTokenBytes. A negative n removes the
// limit, for trusted input only.
func WithMaxTokenBytes(n int64) ReaderOption {
	return func(r *Reader) {
		r.maxTokenBytes = cmp.Or(n, DefaultMaxTokenBytes)
	}
}

// WithMaxElementBytes limits the input bytes of one element the Reader
// decodes as a whole: ARTICLE, HEADER, CATALOG_STRUCTURE,
// CLASSIFICATION_GROUP and ARTICLE_TO_CATALOGGROUP_MAP. The decoded element is
// held in memory until its handler returns, so the limit bounds the memory one
// element can take, including any token inside it.
//
// n == 0 keeps the default, DefaultMaxElementBytes. A negative n removes the
// limit, for trusted input only.
func WithMaxElementBytes(n int64) ReaderOption {
	return func(r *Reader) {
		r.maxElementBytes = cmp.Or(n, DefaultMaxElementBytes)
	}
}

// WithMaxCatalogGroupMapBytes limits the heap the ARTICLE_TO_CATALOGGROUP_MAP
// entries of a document may take. The Reader collects them in its first pass
// to set Article.CatalogGroupIDs, so they stay in memory for the whole
// read. An article's first mapping takes its two IDs plus about 250 bytes,
// each further group of the article its group ID plus about 130 bytes, and a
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

// Do reads the BMEcat file.
//
// You must pass a context, which can be canceled to stop reading.
//
// Do returns an error matching ErrLimitExceeded when the input exceeds one of
// the Reader's limits (see WithMaxTokenBytes, WithMaxElementBytes and
// WithMaxCatalogGroupMapBytes) or elements nest more than 10,000 levels deep.
//
// The handler may implement any combination of HeaderHandler,
// CatalogGroupHandler, ClassificationGroupHandler, ArticleHandler and
// CompletionHandler; only the implemented callbacks are invoked.
func (r *Reader) Do(ctx context.Context, handler any) error {
	_, err := r.r.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	var h struct {
		Header       HeaderHandler
		CatalogGroup CatalogGroupHandler
		ClassifGroup ClassificationGroupHandler
		Article      ArticleHandler
		Complete     CompletionHandler
	}
	if f, ok := handler.(HeaderHandler); ok {
		h.Header = f
	}
	if f, ok := handler.(CatalogGroupHandler); ok {
		h.CatalogGroup = f
	}
	if f, ok := handler.(ClassificationGroupHandler); ok {
		h.ClassifGroup = f
	}
	if f, ok := handler.(ArticleHandler); ok {
		h.Article = f
	}
	if f, ok := handler.(CompletionHandler); ok {
		h.Complete = f
	}

	// The rate limiter reports progress at most once a second.
	var rl *rate.Limiter
	if r.progress != nil {
		rl = rate.NewLimiter(rate.Every(1*time.Second), 1)
	}

	// The 1st pass collects what the handlers need before the articles but the
	// document stores behind them. A single pass goes without.
	pass := 1
	c := &counts{}
	if !r.singlePass {
		c, err = r.count(ctx, rl)
		if err != nil {
			return err
		}
		if _, err := r.r.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("bmecat/reader: unable to seek back to start: %w", err)
		}
		pass = 2
	}

	// The last pass calls the handlers.
	if r.progress != nil {
		r.progress(pass, 0)
	}
	var lastAID string
	dec := internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	var stop bool
	for !stop {
		t, err := dec.Token()
		if err == io.EOF {
			stop = true
			break
		}
		if err != nil {
			return err
		}
		switch se := t.(type) {
		case xml.StartElement:
			switch se.Name.Local {
			case "HEADER":
				var hdr Header
				if err := dec.DecodeElement(&hdr, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode HEADER around byte offset %d: %w", dec.InputOffset(), err)
				}
				hdr.NumberOfArticles = c.articles
				hdr.NumberOfCatalogGroups = c.catalogGroups
				hdr.NumberOfClassificationGroups = c.classifGroups
				hdr.NumberOfArticleToCatalogGroupMaps = c.groups.Len()
				if h.Header != nil {
					if err := h.Header.HandleHeader(&hdr); err != nil {
						if err == io.EOF {
							stop = true
							break
						}
						return fmt.Errorf("bmecat/reader: handler for HEADER returned an error around byte offset %d: %w", dec.InputOffset(), err)
					}
				}
			case "CATALOG_STRUCTURE":
				var cg CatalogGroup
				if err := dec.DecodeElement(&cg, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode CATALOG_GROUP around byte offset %d: %w", dec.InputOffset(), err)
				}
				if h.CatalogGroup != nil {
					if err := h.CatalogGroup.HandleCatalogGroup(&cg); err != nil {
						return fmt.Errorf("bmecat/reader: handler for CATALOG_GROUP %q returned an error around byte offset %d: %w", cg.ID, dec.InputOffset(), err)
					}
				}
			case "CLASSIFICATION_GROUP":
				var cg ClassificationGroup
				if err := dec.DecodeElement(&cg, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode CLASSIFICATION_GROUP around byte offset %d: %w", dec.InputOffset(), err)
				}
				if h.ClassifGroup != nil {
					if err := h.ClassifGroup.HandleClassificationGroup(&cg); err != nil {
						return fmt.Errorf("bmecat/reader: handler for CLASSIFICATION_GROUP %q returned an error around byte offset %d: %w", cg.ID, dec.InputOffset(), err)
					}
				}
			case "ARTICLE":
				var a Article
				if err := dec.DecodeElement(&a, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode ARTICLE after SUPPLIER_AID %q around byte offset %d: %w", lastAID, dec.InputOffset(), err)
				}
				if h.Article != nil {
					// Inject catalog group mappings
					a.CatalogGroupIDs = c.groups.Groups(a.SupplierAID)
					// Call handler
					if err := h.Article.HandleArticle(&a); err != nil {
						return fmt.Errorf("bmecat/reader: handler for ARTICLE %q returned an error around byte offset %d: %w", a.SupplierAID, dec.InputOffset(), err)
					}
				}
				lastAID = a.SupplierAID
			}
		}
		if r.progress != nil && rl.Allow() {
			r.progress(pass, dec.InputOffset())
		}
		select {
		default:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	if h.Complete != nil {
		h.Complete.HandleComplete()
	}

	return nil
}

// counts is what the 1st pass collects. The zero value has no groups.
type counts struct {
	articles      int
	catalogGroups int
	classifGroups int
	groups        *internal.GroupMap
}

// count is the 1st pass: it reads the whole document without calling a
// handler, except for progress.
func (r *Reader) count(ctx context.Context, rl *rate.Limiter) (*counts, error) {
	c := &counts{groups: internal.NewGroupMap(r.maxGroupMapBytes)}
	if r.progress != nil {
		r.progress(1, 0)
	}
	dec := internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	var stop bool
	for !stop {
		t, err := dec.Token()
		if err == io.EOF {
			stop = true
			break
		}
		if err != nil {
			return nil, err
		}
		switch se := t.(type) {
		case xml.StartElement:
			switch se.Name.Local {
			case "ARTICLE":
				c.articles++
			case "CATALOG_STRUCTURE":
				c.catalogGroups++
			case "CLASSIFICATION_GROUP":
				c.classifGroups++
			case "ARTICLE_TO_CATALOGGROUP_MAP":
				var m ArticleToCatalogGroupMap
				if err := dec.DecodeElement(&m, &se); err != nil {
					return nil, fmt.Errorf("bmecat/reader: unable to decode ARTICLE_TO_CATALOGGROUP_MAP around byte offset %d: %w", dec.InputOffset(), err)
				}
				if err := c.groups.Add(m.ArticleID, m.CatalogGroupID); err != nil {
					return nil, fmt.Errorf("bmecat/reader: unable to record ARTICLE_TO_CATALOGGROUP_MAP around byte offset %d: %w", dec.InputOffset(), err)
				}
			}
		}
		if rl != nil && rl.Allow() {
			r.progress(1, dec.InputOffset())
		}
		select {
		default:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c, nil
}
