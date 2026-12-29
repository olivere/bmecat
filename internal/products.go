package internal

// ProductFilter is implemented by a handler that always has a callback for
// products, such as the adapters of package bmecat, to tell the Reader whether
// anybody uses it.
type ProductFilter interface {
	WantsProducts() bool
}
