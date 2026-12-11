package internal

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
)

// ErrLimitExceeded reports that one XML token or one decoded element of the
// input is larger than the reader's limit, or that elements nest deeper than
// MaxDepth. The bmecat, bmecat12 and bmecat2005 packages export this same
// value.
var ErrLimitExceeded = errors.New("bmecat: read limit exceeded")

const (
	// DefaultMaxTokenBytes is the default limit on the input bytes of one
	// XML token: a text node, comment, CDATA section, processing
	// instruction, directive, or a start tag with its attributes.
	DefaultMaxTokenBytes int64 = 8 << 20

	// DefaultMaxElementBytes is the default limit on the input bytes of one
	// element the reader decodes as a whole, such as a PRODUCT or ARTICLE.
	// Decoding an element made of many tiny children (<MIME/>, <FEATURE/>)
	// takes up to about 40 times its input size in heap, so 8 MiB of input
	// can cost some 350 MiB. A content-rich product is about 8 KiB.
	DefaultMaxElementBytes int64 = 8 << 20

	// MaxDepth is how deep elements may nest. xml.Decoder keeps a stack
	// entry of about 100 bytes per open element, so without a bound a
	// document of nothing but start tags costs some 35 times its size in
	// heap. It matches the depth encoding/xml allows when unmarshaling.
	MaxDepth = 10000
)

// readAhead is added to every budget. It exceeds what encoding/xml's bufio
// buffer, a charset decoder and its bufio buffer can hold ahead of the token
// being decoded (4 KiB each), so a token or element at or below its limit
// never trips it.
const readAhead = 64 << 10

// Decoder reads XML tokens and elements like xml.Decoder, but fails with an
// error matching ErrLimitExceeded when one token is larger than maxToken
// bytes, one element decoded or skipped as a whole is larger than
// maxElement bytes, or elements nest deeper than MaxDepth. The byte limits
// count raw input bytes, before any charset decoding.
type Decoder struct {
	dec        *xml.Decoder
	lr         *limitReader
	maxToken   int64
	maxElement int64
	depth      int // open elements returned by Token
}

// NewDecoder returns a Decoder over r. A maxToken or maxElement of zero or
// less removes that limit.
func NewDecoder(r io.Reader, charsetReader func(string, io.Reader) (io.Reader, error), maxToken, maxElement int64) *Decoder {
	lr := &limitReader{r: r}
	dec := xml.NewDecoder(lr)
	dec.CharsetReader = charsetReader
	return &Decoder{dec: dec, lr: lr, maxToken: maxToken, maxElement: maxElement}
}

// Token returns the next XML token, as xml.Decoder.Token does.
func (d *Decoder) Token() (xml.Token, error) {
	d.lr.limit(d.maxToken, "")
	t, err := d.dec.Token()
	if err != nil {
		return t, err
	}
	switch t.(type) {
	case xml.StartElement:
		d.depth++
		if d.depth > MaxDepth {
			return nil, fmt.Errorf("%w: elements nest deeper than %d levels", ErrLimitExceeded, MaxDepth)
		}
	case xml.EndElement:
		d.depth--
	}
	return t, nil
}

// DecodeElement decodes the element that start, the token Token just
// returned, opens, as xml.Decoder.DecodeElement does.
func (d *Decoder) DecodeElement(v any, start *xml.StartElement) error {
	d.lr.limit(d.maxElement, start.Name.Local)
	if err := d.dec.DecodeElement(v, start); err != nil {
		return err
	}
	d.depth--
	return nil
}

// Skip consumes the element whose start tag Token just returned, as
// xml.Decoder.Skip does. name is the element's name for the error.
func (d *Decoder) Skip(name string) error {
	d.lr.limit(d.maxElement, name)
	if err := d.dec.Skip(); err != nil {
		return err
	}
	d.depth--
	return nil
}

// InputOffset returns the input stream byte offset of the current decoder
// position, as xml.Decoder.InputOffset does.
func (d *Decoder) InputOffset() int64 {
	return d.dec.InputOffset()
}

// limitReader counts the bytes read through it since the last call to limit
// and fails once they exceed that budget.
type limitReader struct {
	r       io.Reader
	n       int64  // bytes read since the last call to limit
	max     int64  // budget; <= 0 means no limit
	element string // element name for the error, "" for a token
}

// limit starts a budget of max bytes for the next token, or for the element
// named element when it is not empty. A max of zero or less removes the
// limit.
func (l *limitReader) limit(max int64, element string) {
	l.n, l.max, l.element = 0, max, element
}

// Read reads from the underlying reader unless the bytes read since the last
// call to limit already exceed the budget.
func (l *limitReader) Read(p []byte) (int, error) {
	if l.max > 0 && l.n-readAhead > l.max {
		if l.element != "" {
			return 0, fmt.Errorf("%w: element %s is larger than %d bytes", ErrLimitExceeded, l.element, l.max)
		}
		return 0, fmt.Errorf("%w: an XML token is larger than %d bytes", ErrLimitExceeded, l.max)
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	return n, err
}
