package internal

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
)

// ErrLimitExceeded reports that the input exceeds one of the reader's limits:
// one XML token, one decoded element, the elements open at one time, the
// nesting depth, or the product-to-group mappings. The bmecat, bmecat12 and
// bmecat2005 packages export this same value.
var ErrLimitExceeded = errors.New("bmecat: read limit exceeded")

const (
	// DefaultMaxTokenBytes is the default limit on the input bytes of one
	// XML token: a text node, comment, CDATA section, processing
	// instruction, directive, or a start tag with its attributes. The same
	// limit applies to what xml.Decoder keeps for the elements open at one
	// time.
	DefaultMaxTokenBytes int64 = 8 << 20

	// DefaultMaxElementBytes is the default limit on the input bytes of one
	// element the reader decodes as a whole, such as a PRODUCT or ARTICLE.
	// Decoding an element made of many tiny children (<MIME/>, <FEATURE/>)
	// takes up to about 40 times its input size in heap, so 8 MiB of input
	// can cost some 350 MiB. A content-rich product is about 8 KiB.
	DefaultMaxElementBytes int64 = 8 << 20

	// MaxDepth is how deep elements may nest, the depth encoding/xml allows
	// when unmarshaling. It bounds the number of open elements; the bytes
	// xml.Decoder keeps for them count against the token limit.
	MaxDepth = 10000
)

// readAhead is added to every byte budget. It exceeds what the source, a charset
// decoder and the source behind it can hold ahead of the token being decoded
// (4 KiB per buffer), so a token or element at or below its limit never trips
// it.
const readAhead = 64 << 10

// stackEntryBytes is the heap xml.Decoder takes for one entry of its element
// and namespace stack, beyond the strings the entry holds.
const stackEntryBytes = 64

// Decoder reads XML tokens and elements like xml.Decoder, but fails with an
// error matching ErrLimitExceeded when
//
//   - one token is larger than maxToken bytes,
//   - one element decoded or skipped as a whole is larger than maxElement
//     bytes,
//   - the names and namespace declarations xml.Decoder keeps for the elements
//     open at one time take more than maxToken bytes, or
//   - elements nest deeper than MaxDepth.
//
// The byte limits count raw input bytes, before any charset decoding. A
// negative limit removes it.
type Decoder struct {
	dec        *xml.Decoder
	lr         *limitReader
	maxToken   int64
	maxElement int64
	open       []int64 // bytes kept for each open element
	openBytes  int64   // sum of open

	src          *source
	skippedBytes int64 // bytes SkipContent hid from dec
	skippedLines int   // line breaks SkipContent hid from dec
}

// NewDecoder returns a Decoder over r.
func NewDecoder(r io.Reader, charsetReader func(string, io.Reader) (io.Reader, error), maxToken, maxElement int64) *Decoder {
	lr := &limitReader{r: r, tokenMax: -1, elemMax: -1}
	d := &Decoder{lr: lr, maxToken: maxToken, maxElement: maxElement, src: newSource(lr)}
	d.dec = xml.NewDecoder(d.src)
	if charsetReader != nil {
		d.dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
			r, err := charsetReader(charset, input)
			if err != nil || r == nil {
				return r, err
			}
			d.src = newSource(r)
			return d.src, nil
		}
	}
	return d
}

// Token returns the next XML token, as xml.Decoder.Token does.
func (d *Decoder) Token() (xml.Token, error) {
	d.lr.limitToken(d.maxToken)
	t, err := d.dec.Token()
	if err != nil {
		return t, d.fixLine(err)
	}
	switch t := t.(type) {
	case xml.StartElement:
		if err := d.openElement(openElementBytes(t)); err != nil {
			return nil, err
		}
	case xml.EndElement:
		d.closeElement()
	}
	return t, nil
}

// fixLine adds the lines SkipContent hid from xml.Decoder to its syntax errors.
func (d *Decoder) fixLine(err error) error {
	if se, ok := err.(*xml.SyntaxError); ok && d.skippedLines > 0 {
		return &xml.SyntaxError{Msg: se.Msg, Line: se.Line + d.skippedLines}
	}
	return err
}

// openElementBytes estimates what xml.Decoder keeps while the element start
// opens is open: its name, and the prefix and URL of each namespace
// declaration among its attributes, each with a stack entry.
func openElementBytes(start xml.StartElement) int64 {
	n := int64(len(start.Name.Space) + len(start.Name.Local) + stackEntryBytes)
	for _, a := range start.Attr {
		if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
			n += int64(len(a.Name.Local) + len(a.Value) + stackEntryBytes)
		}
	}
	return n
}

// openElement records an element for which xml.Decoder keeps the given number
// of bytes while it is open.
func (d *Decoder) openElement(kept int64) error {
	if len(d.open) >= MaxDepth {
		return fmt.Errorf("%w: elements nest deeper than %d levels", ErrLimitExceeded, MaxDepth)
	}
	d.open = append(d.open, kept)
	d.openBytes += kept
	if d.maxToken >= 0 && d.openBytes > d.maxToken {
		return fmt.Errorf("%w: the open elements take more than %d bytes", ErrLimitExceeded, d.maxToken)
	}
	return nil
}

// closeElement forgets the innermost open element.
func (d *Decoder) closeElement() {
	if len(d.open) == 0 {
		return
	}
	d.openBytes -= d.open[len(d.open)-1]
	d.open = d.open[:len(d.open)-1]
}

// DecodeElement decodes the element that start, the token Token just
// returned, opens, as xml.Decoder.DecodeElement does. Inside the element
// only the element limit applies: xml.Decoder reads the element's tokens
// itself, and its ",innerxml" fields need it to read the bytes.
func (d *Decoder) DecodeElement(v any, start *xml.StartElement) error {
	d.lr.limitToken(-1)
	d.lr.limitElement(d.maxElement, start.Name.Local)
	defer d.lr.limitElement(-1, "")
	if err := d.dec.DecodeElement(v, start); err != nil {
		return d.fixLine(err)
	}
	d.closeElement()
	return nil
}

// Skip consumes the element whose start tag Token just returned, as
// xml.Decoder.Skip does. It reads the element through Token, so every
// limit applies inside it. name is the element's name for the error.
func (d *Decoder) Skip(name string) error {
	d.lr.limitElement(d.maxElement, name)
	defer d.lr.limitElement(-1, "")
	for depth := len(d.open); len(d.open) >= depth; {
		if _, err := d.Token(); err != nil {
			return err
		}
	}
	return nil
}

// Depth returns the number of open elements, including the one whose start tag
// Token just returned.
func (d *Decoder) Depth() int {
	return len(d.open)
}

// InputOffset returns the input stream byte offset of the current decoder
// position, as xml.Decoder.InputOffset does.
func (d *Decoder) InputOffset() int64 {
	return d.dec.InputOffset() + d.skippedBytes
}

// limitReader counts the bytes read through it against two budgets: one for
// the current token and one for the element being decoded or skipped.
type limitReader struct {
	r        io.Reader
	tokenN   int64 // bytes read since limitToken
	tokenMax int64 // < 0 means no limit
	elemN    int64 // bytes read since limitElement
	elemMax  int64 // < 0 means no limit
	elemName string
}

// limitToken starts a budget of max bytes for the next token. A negative max
// removes the limit.
func (l *limitReader) limitToken(max int64) {
	l.tokenN, l.tokenMax = 0, max
}

// limitElement starts a budget of max bytes for the element named name. A
// negative max removes the limit.
func (l *limitReader) limitElement(max int64, name string) {
	l.elemN, l.elemMax, l.elemName = 0, max, name
}

// Read reads from the underlying reader unless the bytes read already exceed
// a budget.
func (l *limitReader) Read(p []byte) (int, error) {
	if l.tokenMax >= 0 && l.tokenN-readAhead > l.tokenMax {
		return 0, fmt.Errorf("%w: an XML token is larger than %d bytes", ErrLimitExceeded, l.tokenMax)
	}
	if l.elemMax >= 0 && l.elemN-readAhead > l.elemMax {
		return 0, fmt.Errorf("%w: element %s is larger than %d bytes", ErrLimitExceeded, l.elemName, l.elemMax)
	}
	n, err := l.r.Read(p)
	l.tokenN += int64(n)
	l.elemN += int64(n)
	return n, err
}
