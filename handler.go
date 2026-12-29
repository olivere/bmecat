package bmecat

// The handler interfaces mirror those of the bmecat12 and bmecat2005 packages,
// but receive the version-neutral types. A handler passed to Reader.Do may
// implement any combination of them; only the implemented callbacks are
// invoked.

// HeaderHandler is called when the Reader passed the BMEcat HEADER element.
//
// HandleHeader may return io.EOF to stop the Reader from continuing to read;
// Reader.Do then returns nil. Any other error also stops the Reader and is
// returned from Reader.Do.
type HeaderHandler interface {
	HandleHeader(*Header) error
}

// CatalogGroupSystemHandler is called for each CATALOG_GROUP_SYSTEM, before the
// HandleCatalogGroup calls for its groups. The system has its ID, name and
// description, but Groups is nil.
type CatalogGroupSystemHandler interface {
	HandleCatalogGroupSystem(*CatalogGroupSystem) error
}

// CatalogGroupHandler is called for each CATALOG_STRUCTURE element.
type CatalogGroupHandler interface {
	HandleCatalogGroup(*CatalogGroup) error
}

// ClassificationSystemHandler is called for each CLASSIFICATION_SYSTEM, before
// the HandleClassificationGroup calls for its groups. The system has all its
// fields except Groups, which is nil.
type ClassificationSystemHandler interface {
	HandleClassificationSystem(*ClassificationSystem) error
}

// ClassificationGroupHandler is called for each CLASSIFICATION_GROUP element.
type ClassificationGroupHandler interface {
	HandleClassificationGroup(*ClassificationGroup) error
}

// ProductHandler is called for each product (ARTICLE in 1.2, PRODUCT in 2005).
//
// When the handler implements neither ProductHandler nor
// CatalogGroupMappingHandler, the Reader skips the content of the products,
// which is much faster, and does not report invalid values in it.
type ProductHandler interface {
	HandleProduct(*Product) error
}

// CatalogGroupMappingHandler is called for each product-to-group mapping whose
// product the Reader did not find before it in the document. An update can move
// a product between groups without repeating it. The mappings of the products in
// the document are in Product.CatalogGroupIDs and
// Product.RemovedCatalogGroupIDs instead.
type CatalogGroupMappingHandler interface {
	HandleCatalogGroupMapping(*CatalogGroupMapping) error
}

// CompletionHandler is called once when the Reader is done parsing, also when
// HandleHeader stopped it with io.EOF. It is not called when Reader.Do returns
// an error.
type CompletionHandler interface {
	HandleComplete()
}
