package bmecat12

import (
	"cmp"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"time"

	"github.com/olivere/bmecat/internal"
)

// HeaderHandler specifies the interface for a handler that wants to
// get notified when the BMEcat HEADER data were read.
type HeaderHandler interface {
	// HandleHeader, when implemented by a handler, is called when the
	// Reader passed the BMEcat HEADER element.
	//
	// HandleHeader may return io.EOF to stop the Reader from continuing
	// to read; Do then returns nil. Any other error will also stop the
	// Reader, and the error is passed to the caller of the Reader's Do method.
	HandleHeader(*Header) error
}

// CatalogGroupHandler, if implemented by a handler, is called whenever
// the Reader passed a CATALOG_STRUCTURE element with a category.
type CatalogGroupHandler interface {
	HandleCatalogGroup(*CatalogGroup) error
}

// CatalogGroupSystemHandler, if implemented by a handler, is called when the
// Reader reaches a CATALOG_GROUP_SYSTEM, before the HandleCatalogGroup calls
// for its groups. The system has its ID, name and description, but Groups is
// nil.
type CatalogGroupSystemHandler interface {
	HandleCatalogGroupSystem(*CatalogGroupSystem) error
}

// ClassificationGroupHandler, if implemented by a handler, is called whenever
// the Reader passed a CLASSIFICATION_GROUP element with a category.
type ClassificationGroupHandler interface {
	HandleClassificationGroup(*ClassificationGroup) error
}

// ClassificationSystemHandler, if implemented by a handler, is called when the
// Reader reaches a CLASSIFICATION_SYSTEM, before the HandleClassificationGroup
// calls for its groups. The system has all its fields except Groups, which is
// nil.
type ClassificationSystemHandler interface {
	HandleClassificationSystem(*ClassificationSystem) error
}

// ArticleHandler, if implemented by a handler, is called whenever
// the Reader passed an ARTICLE element with a product. When the handler
// implements neither ArticleHandler nor CatalogGroupMappingHandler, the Reader
// skips the content of the articles and does not report invalid values in it.
type ArticleHandler interface {
	HandleArticle(*Article) error
}

// CatalogGroupMappingHandler, if implemented by a handler, is called for each
// ARTICLE_TO_CATALOGGROUP_MAP whose article the Reader did not find before it in the
// document. An update can move an article between groups without repeating it.
// The mappings of the articles in the document are in Article.CatalogGroupIDs and
// Article.RemovedCatalogGroupIDs instead.
type CatalogGroupMappingHandler interface {
	HandleCatalogGroupMapping(*ArticleToCatalogGroupMap) error
}

// CompletionHandler, if implemented by a handler, is called once when
// the Reader is done parsing the BMEcat document, also when HandleHeader
// stopped it with io.EOF. It is not called when Do returns an error.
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
// parser (currently 1 or 2) and the current byte offset into the XML file.
type ReaderProgress func(pass int, offset int64)

// WithReaderProgress specifies a callback that is invoked periodically to
// report progress as the BMEcat file is read.
func WithReaderProgress(f ReaderProgress) ReaderOption {
	return func(r *Reader) {
		r.progress = f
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
// read. An article takes its ID plus about 150 bytes with its first group and
// about 30 bytes for each further one, or 100 beyond 16 groups. A distinct
// group ID takes its length plus about 80 bytes, a repeated mapping nothing.
// These figures assume Go's maps at their worst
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
// CatalogGroupSystemHandler, CatalogGroupHandler, ClassificationSystemHandler,
// ClassificationGroupHandler, ArticleHandler, CatalogGroupMappingHandler and
// CompletionHandler; only the implemented callbacks are invoked.
//
// Do reads the file twice: the first pass counts the elements and collects the
// catalog group mappings, the second calls the handlers. When Do returns an
// error, handlers may already have been called for the elements before it.
func (r *Reader) Do(ctx context.Context, handler any) error {
	_, err := r.r.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}

	var h struct {
		Header        HeaderHandler
		CatalogSystem CatalogGroupSystemHandler
		CatalogGroup  CatalogGroupHandler
		ClassifSystem ClassificationSystemHandler
		ClassifGroup  ClassificationGroupHandler
		Article       ArticleHandler
		Complete      CompletionHandler
		Mapping       CatalogGroupMappingHandler
	}
	if f, ok := handler.(HeaderHandler); ok {
		h.Header = f
	}
	if f, ok := handler.(CatalogGroupSystemHandler); ok {
		h.CatalogSystem = f
	}
	if f, ok := handler.(ClassificationSystemHandler); ok {
		h.ClassifSystem = f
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
	if f, ok := handler.(internal.ProductFilter); ok && !f.WantsProducts() {
		h.Article = nil
	}
	if f, ok := handler.(CatalogGroupMappingHandler); ok {
		h.Mapping = f
	}
	if f, ok := handler.(CompletionHandler); ok {
		h.Complete = f
	}

	var numArticles int
	var numCatalogGroups int
	var numClassifGroups int
	var reported time.Time // when progress was last reported
	groups := internal.NewGroupMap(r.maxGroupMapBytes)
	removed := groups.NewSibling() // mappings with mode="delete"

	// 1st pass
	if r.progress != nil {
		r.progress(1, 0)
	}
	dec := internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	systems := systemCollector{dec: dec, max: r.maxElementBytes}
	if h.CatalogSystem != nil {
		systems.catalog = make(map[int64]*CatalogGroupSystem)
	}
	if h.ClassifSystem != nil {
		systems.classif = make(map[int64]*ClassificationSystem)
	}
	var stop bool
	for !stop {
		offset := dec.InputOffset()
		t, err := dec.Token()
		if err == io.EOF {
			stop = true
			break
		}
		if err != nil {
			return err
		}
		switch se := t.(type) {
		case xml.EndElement:
			systems.end()
		case xml.StartElement:
			if err := systems.start(&se, offset); err != nil {
				return err
			}
			switch se.Name.Local {
			case "ARTICLE":
				numArticles++
				if err := dec.SkipContent(ctx); err != nil {
					return err
				}
			case "CATALOG_STRUCTURE":
				numCatalogGroups++
			case "CLASSIFICATION_GROUP":
				numClassifGroups++
			case "ARTICLE_TO_CATALOGGROUP_MAP":
				var m ArticleToCatalogGroupMap
				if err := dec.DecodeElement(&m, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode ARTICLE_TO_CATALOGGROUP_MAP around byte offset %d: %w", dec.InputOffset(), err)
				}
				target := groups
				if m.Mode == "delete" {
					target = removed
				}
				if err := target.Add(m.ArticleID, m.CatalogGroupID); err != nil {
					return fmt.Errorf("bmecat/reader: unable to record ARTICLE_TO_CATALOGGROUP_MAP around byte offset %d: %w", dec.InputOffset(), err)
				}
			}
		}
		if r.progress != nil && time.Since(reported) >= time.Second {
			reported = time.Now()
			r.progress(1, dec.InputOffset())
		}
		select {
		default:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// Seek back to start
	if _, err := r.r.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("bmecat/reader: unable to seek back to start: %w", err)
	}

	// 2nd pass
	if r.progress != nil {
		r.progress(2, 0)
	}
	var lastAID string
	dec = internal.NewDecoder(r.r, r.charsetReader, r.maxTokenBytes, r.maxElementBytes)
	stop = false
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
				hdr.NumberOfArticles = numArticles
				hdr.NumberOfCatalogGroups = numCatalogGroups
				hdr.NumberOfClassificationGroups = numClassifGroups
				hdr.NumberOfArticleToCatalogGroupMaps = groups.Len()
				if h.Header != nil {
					if err := h.Header.HandleHeader(&hdr); err != nil {
						if err == io.EOF {
							stop = true
							break
						}
						return fmt.Errorf("bmecat/reader: handler for HEADER returned an error around byte offset %d: %w", dec.InputOffset(), err)
					}
				}
			case "CATALOG_GROUP_SYSTEM":
				if cs := systems.catalog[dec.InputOffset()]; cs != nil {
					if err := h.CatalogSystem.HandleCatalogGroupSystem(cs); err != nil {
						return fmt.Errorf("bmecat/reader: handler for CATALOG_GROUP_SYSTEM %q returned an error around byte offset %d: %w", cs.ID, dec.InputOffset(), err)
					}
				}
			case "CLASSIFICATION_SYSTEM":
				if cs := systems.classif[dec.InputOffset()]; cs != nil {
					if err := h.ClassifSystem.HandleClassificationSystem(cs); err != nil {
						return fmt.Errorf("bmecat/reader: handler for CLASSIFICATION_SYSTEM %q returned an error around byte offset %d: %w", cs.Name, dec.InputOffset(), err)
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
				if h.Article == nil && h.Mapping == nil {
					if err := dec.SkipContent(ctx); err != nil {
						return err
					}
					break
				}
				var a Article
				if err := dec.DecodeElement(&a, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode ARTICLE after SUPPLIER_AID %q around byte offset %d: %w", lastAID, dec.InputOffset(), err)
				}
				if h.Article != nil {
					// Inject catalog group mappings
					a.CatalogGroupIDs = groups.Groups(a.SupplierAID)
					a.RemovedCatalogGroupIDs = removed.Groups(a.SupplierAID)
					// Call handler
					if err := h.Article.HandleArticle(&a); err != nil {
						return fmt.Errorf("bmecat/reader: handler for ARTICLE %q returned an error around byte offset %d: %w", a.SupplierAID, dec.InputOffset(), err)
					}
				}
				lastAID = a.SupplierAID
				if h.Mapping != nil {
					groups.SetFound(a.SupplierAID)
					removed.SetFound(a.SupplierAID)
				}
			case "ARTICLE_TO_CATALOGGROUP_MAP":
				if h.Mapping == nil {
					break
				}
				var m ArticleToCatalogGroupMap
				if err := dec.DecodeElement(&m, &se); err != nil {
					return fmt.Errorf("bmecat/reader: unable to decode ARTICLE_TO_CATALOGGROUP_MAP around byte offset %d: %w", dec.InputOffset(), err)
				}
				if groups.Found(m.ArticleID) || removed.Found(m.ArticleID) {
					break
				}
				if err := h.Mapping.HandleCatalogGroupMapping(&m); err != nil {
					return fmt.Errorf("bmecat/reader: handler for ARTICLE_TO_CATALOGGROUP_MAP of %q returned an error around byte offset %d: %w", m.ArticleID, dec.InputOffset(), err)
				}
			}
		}
		if r.progress != nil && time.Since(reported) >= time.Second {
			reported = time.Now()
			r.progress(2, dec.InputOffset())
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
