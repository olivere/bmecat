/*
Package bmecat reads and writes BMEcat files of either supported version, 1.2
and 2005, through a single, version-neutral API.

BMEcat is a standard for electronic product catalogs.
See https://www.bmecat.org/ for details about the format.
The specifications are available at
https://www.bme.de/initiativen/bmecat/download/.

# Version-neutral reading

[Reader] auto-detects the version from the root <BMECAT version="…"> element
and dispatches to the bmecat12 or bmecat2005 reader, normalizing both into the
version-neutral types in this package. A caller implements the handler
interfaces it cares about ([HeaderHandler], [ProductHandler],
[CatalogGroupSystemHandler], [CatalogGroupHandler],
[ClassificationSystemHandler], [ClassificationGroupHandler],
[CatalogGroupMappingHandler], [CompletionHandler]) once, and ingests 1.2 and
2005 catalogs through the same code path:

	r := bmecat.NewReader(file)
	err := r.Do(ctx, handler)

Do returns an error without reading when the handler implements none of those
interfaces. A misspelled method name still compiles as long as the handler
implements at least one other interface; an assertion such as
var _ bmecat.ProductHandler = myHandler{} turns it into a compile error.

The neutral model exposes the fields the two versions have in common. In
particular [Product.GTIN] unifies the 1.2 EAN element and the 2005
INTERNATIONAL_PID element behind a single accessor. For 2005 documents that
carry more than one INTERNATIONAL_PID, [Product.PIDs] preserves every typed
identifier so a read-modify-write keeps them all.

BMEcat 2005 lets many text elements repeat once per language (the spec's
dtMLSTRING type). Those neutral fields are [LocalizedStrings], keeping every
variant in document order: [LocalizedStrings.Get] picks one by language (falling
back to the first variant), [LocalizedStrings.Value] returns the first,
[LocalizedStrings.All] returns every value for a language (for elements that
repeat, such as KEYWORD), and [Localized] builds the common single-language
value. Every element the 2005 schema types as dtMLSTRING is covered: on the
neutral model the catalog name; product short/long description, manufacturer type
description, keywords, remarks and segments; feature group name, feature names
and values; MIME source and description — and, in the bmecat2005 package,
additionally address parts, MIME alt, feature descriptions/value-details/variant
values, catalog-group keywords, classification-group synonyms and classification
system level names. Identifiers and codes typed as plain strings (e.g.
MANUFACTURER_NAME, FUNIT, the classification system name) stay scalar.

BMEcat 1.2 has no per-element lang attribute, so the bmecat12 structs stay
scalar: reading 1.2 yields a single language-less variant, and writing the
neutral model to 1.2 emits the variant matching the catalog language (falling
back to the first), which is lossy for multi-language data. The lang attribute is
written (in 2005) only for variants that set a language, so single-language
catalogs round-trip unchanged.

Prices are exposed two ways. [Product.Prices] is a flat list of every price
block, convenient when the grouping does not matter. [Product.PriceDetails]
preserves the ARTICLE_PRICE_DETAILS / PRODUCT_PRICE_DETAILS wrapper grouping,
including each wrapper's validity dates ([PriceDetails.ValidStart] /
[PriceDetails.ValidEnd], nil when the source omits them) — so a consumer can
pick the currently-valid block or detect a price calendar (several dated
wrappers). [Product.CurrentPriceDetails] selects the wrapper valid at a given
time, [Product.ValidPriceDetails] returns every match, and
[PriceDetails.PriceFor] resolves the graduated/scale tier for an order
quantity.

A caller that needs to gate on the document-level transaction — for example to
reject incremental updates and only accept full catalogs — can detect it before
the full read, mirroring [Reader.DetectVersion]:

	switch tx, err := r.DetectTransaction(); {
	case err != nil:
		return err
	case tx.IsUpdate():
		return fmt.Errorf("only full catalogs are supported, got %s", tx)
	}

The same value is also surfaced on [Header.Transaction] during Do, for callers
that read it as part of a full parse.

The reader reads the file twice. The first pass counts the products and groups
and collects the product-to-group mappings, which BMEcat stores behind the
products. It also collects the name and description of each group system for a
[CatalogGroupSystemHandler] or [ClassificationSystemHandler], because the
description of a CATALOG_GROUP_SYSTEM follows its groups. The second pass
decodes the elements and calls the handlers.

The first pass skips the content of the products. It only checks that their tags
match and that they keep to the limits on tokens, open elements and depth (see
below), so these errors, and a file that is cut off, are reported before any
handler is called. Any other error inside a product, such as an unknown entity,
a number that does not parse or a product over the element limit, is reported
when the second pass gets there, after handlers were called for the products
before it. A caller that must not keep part of a catalog should therefore commit
its work only once Do returned nil.

For a handler that is neither a [ProductHandler] nor a
[CatalogGroupMappingHandler], the second pass skips the content of the products
as well. Reading only the header and the groups is much faster that way, but
the errors that the first pass does not find in a product are not reported.

The reader decodes any encoding the XML prolog declares by a label of the
WHATWG Encoding Standard: UTF-8, the ISO-8859 family, Windows code pages, and
CJK encodings such as GBK, GB18030, Big5, Shift-JIS and EUC-KR. Following that
standard, it decodes ISO-8859-1 as Windows-1252 and GB2312 as GBK, which is how
most catalogs with those labels are actually encoded. Other encodings, such as
IBM437 or UTF-32, fail with an error.

# Limits for untrusted input

encoding/xml holds a whole XML token in memory, and the reader decodes each
PRODUCT or ARTICLE as a whole, so a single huge text node, or a product made of
millions of small elements, would take memory in proportion to its size. The
reader bounds what one document can make it hold:

  - [WithMaxTokenBytes] limits the input bytes of one token: a text node,
    comment, CDATA section, processing instruction, directive, or a start tag
    with its attributes. The names and namespace declarations encoding/xml
    keeps for the elements open at one time count against the same limit.
  - [WithMaxElementBytes] limits the input bytes of one element the reader
    decodes or skips as a whole: a product, the header, a catalog or
    classification group, a product-to-group mapping. While the reader decodes
    such an element, only this limit applies to the tokens inside it.
    The names and descriptions of all group systems, which the reader collects
    for a [CatalogGroupSystemHandler] or [ClassificationSystemHandler], count
    against the same number of bytes together.
  - [WithMaxCatalogGroupMapBytes] limits the heap of the product-to-group
    mappings, which the reader collects before the products to set
    [Product.CatalogGroupIDs]. A product takes its ID plus about 150 bytes
    with its first group and about 30 bytes for each further one, or 100
    beyond 16 groups. A distinct group ID is kept once and takes its length
    plus about 80 bytes. A repeated mapping is dropped and costs nothing.
  - Elements may nest at most 10,000 levels deep, the depth encoding/xml
    allows when unmarshaling. This bound is fixed.

The token and element limits default to 8 MiB ([DefaultMaxTokenBytes],
[DefaultMaxElementBytes]); a content-rich product is about 8 KiB. Decoding an
element of many tiny children takes up to about 40 times its input size in
heap, so the default element limit costs at most some 350 MiB. A start tag
made of many small attributes just under the default token limit takes about
as much, and one made of namespace declarations makes encoding/xml allocate
about 32 times its size before the reader can reject it. The mapping budget
defaults to 512 MiB ([DefaultMaxCatalogGroupMapBytes]), some 3 million
products with one group each.

The byte limits count raw input bytes before charset decoding, so a
single-byte charset such as windows-1252 can grow a token up to three times
when decoded to UTF-8. A token or element at its limit always passes; the
reader tolerates up to 64 KiB more for the bytes encoding/xml reads ahead.
Past a limit, [Reader.Do], [Reader.DetectVersion] and
[Reader.DetectTransaction] return an error matching [ErrLimitExceeded]:

	r := bmecat.NewReader(file, bmecat.WithMaxElementBytes(1<<20))
	if err := r.Do(ctx, handler); errors.Is(err, bmecat.ErrLimitExceeded) {
		// The document exceeds one of the reader's limits.
	}

Passing 0 to one of the options keeps its default. A negative value removes
the limit, for trusted input only. The bmecat12 and bmecat2005 readers take
the same options and return the same error value.

# Version-neutral writing

[Writer] is the streaming, write-path counterpart of [Reader]: a caller
implements a [CatalogWriter] (a header plus a channel of products), selects a
target version with [WithVersion], and Writer emits a valid BMEcat 1.2 or 2005
document, converting the neutral model to the version-specific one at the
boundary:

	w := bmecat.NewWriter(out, bmecat.WithVersion(bmecat.Version2005))
	err := w.Do(ctx, catalog) // catalog implements bmecat.CatalogWriter

For most callers, [Writer.WriteFunc] is the ergonomic default: it takes a header
and a pull-style producer that streams products by calling yield, keeping the
streaming property while removing the channel bookkeeping the [CatalogWriter]
interface requires:

	err := w.WriteFunc(ctx, header, func(yield func(*bmecat.Product) error) error {
		for rows.Next() {
			if err := yield(buildProduct(rows)); err != nil {
				return err
			}
		}
		return rows.Err()
	})

Canceling ctx stops a write. A [CatalogWriter] gets a context derived from it,
which Do cancels when it returns, also after a success, so that a producer never
keeps waiting for a writer that is gone. Anything that must outlive Do, such as
a database transaction committed afterwards, belongs on your own context.

As with reading, writing is streaming — each product is converted and encoded as
it arrives, so even a very large catalog is never held in memory at once — and
the neutral model carries only the fields the two versions share, so the output
covers those common fields.

The document-level transaction defaults to T_NEW_CATALOG; [WithTransaction]
selects an update transaction instead. Data that is bounded and known up front
is given as configuration rather than streamed: [WithClassificationSystem] emits
a CLASSIFICATION_SYSTEM (such as an eCl@ss tree) before the products of a new
catalog. [WithProgress] reports the number of products written so far after
each one.

[WithCatalogGroupSystem] emits the CATALOG_GROUP_SYSTEM, the navigation tree, of
a new catalog. A product joins a group of the tree by its ID in
[Product.CatalogGroupIDs], the same field the reader sets. BMEcat stores these
mappings behind the last product, so the writer remembers them while the
products stream through, which takes some 20 MiB for a million products. In a
product update, CatalogGroupIDs adds mappings and
[Product.RemovedCatalogGroupIDs] deletes them; an update carries no tree.
[WithCatalogGroupMappings] adds mappings of products the document does not
contain, and a [CatalogGroupMappingHandler] reads them, so an update can move a
product between groups without repeating it.

Callers that need raw, version-specific fidelity (including 2005-only fields
such as PRODUCT_LOGISTIC_DETAILS, or writing version-specific elements) can use
the github.com/olivere/bmecat/bmecat12 and github.com/olivere/bmecat/bmecat2005
packages directly.
*/
package bmecat
