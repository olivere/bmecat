package internal

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
)

// source is the buffered io.ByteReader a Decoder puts under its xml.Decoder.
// xml.Decoder does not buffer an io.ByteReader again, so after a start tag
// the next byte of the source is the first byte of the element's content, and
// SkipContent can move on from there without the xml.Decoder.
type source struct {
	r          io.Reader
	buf        []byte
	pos, end   int // buf[pos:end] is not consumed yet
	err        error
	loaded     int64 // bytes read from r
	prev, last byte  // the last two bytes ReadByte returned
}

func newSource(r io.Reader) *source {
	return &source{r: r, buf: make([]byte, 4096)}
}

// fill reads more bytes behind those not consumed yet. It returns an error
// only when it read none.
func (s *source) fill() error {
	s.end = copy(s.buf, s.buf[s.pos:s.end])
	s.pos = 0
	for range 100 {
		if s.err != nil {
			return s.err
		}
		var n int
		n, s.err = s.r.Read(s.buf[s.end:])
		s.end += n
		s.loaded += int64(n)
		if n > 0 {
			return nil
		}
	}
	return io.ErrNoProgress
}

func (s *source) ReadByte() (byte, error) {
	if s.pos == s.end {
		if err := s.fill(); err != nil {
			return 0, err
		}
	}
	b := s.buf[s.pos]
	s.pos++
	s.prev, s.last = s.last, b
	return b, nil
}

// Read is what a charset reader reads through.
func (s *source) Read(p []byte) (int, error) {
	if s.pos == s.end {
		if err := s.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, s.buf[s.pos:s.end])
	s.pos += n
	return n, nil
}

// consumed returns the number of bytes taken from the source.
func (s *source) consumed() int64 {
	return s.loaded - int64(s.end-s.pos)
}

// SkipContent moves to the end tag of the element whose start tag Token just
// returned, so that Token returns that end tag next. It is much faster than
// reading the content through Token, because it only looks at the structure:
// it fails like Token when the content is cut off, when a start and an end
// tag do not match, and when a limit on tokens, open elements or depth is
// exceeded, but it does not check names, attributes, characters and entities.
// The namespace of an element does not count as open element bytes here.
func (d *Decoder) SkipContent(ctx context.Context) error {
	if d.src.prev == '/' && d.src.last == '>' {
		return nil // <PRODUCT/>
	}
	k := skipper{d: d, src: d.src, ctx: ctx, lineFrom: d.src.pos}
	start, depth, openBytes := d.src.consumed(), len(d.open), d.openBytes
	err := k.skip(depth)
	if err == io.EOF {
		err = k.syntaxError("unexpected EOF")
	}
	k.countLines()
	d.skippedBytes += d.src.consumed() - start
	d.skippedLines += k.lines
	d.open, d.openBytes = d.open[:depth], openBytes
	return err
}

// skipper holds the state of one SkipContent.
type skipper struct {
	d        *Decoder
	src      *source
	ctx      context.Context
	names    []byte // names of the open elements inside the skipped one
	ends     []int  // end of each name in names
	lines    int    // line breaks consumed
	lineFrom int    // where in the buffer to count line breaks from
}

func (k *skipper) countLines() {
	k.lines += bytes.Count(k.src.buf[k.lineFrom:k.src.pos], []byte{'\n'})
	k.lineFrom = k.src.pos
}

// syntaxError returns the error xml.Decoder reports for msg at the current
// position.
func (k *skipper) syntaxError(msg string) error {
	k.countLines()
	line, _ := k.d.dec.InputPos()
	return &xml.SyntaxError{Msg: msg, Line: line + k.d.skippedLines + k.lines}
}

// fill reads more input unless the context is done.
func (k *skipper) fill() error {
	if err := k.ctx.Err(); err != nil {
		return err
	}
	k.countLines()
	err := k.src.fill()
	k.lineFrom = k.src.pos
	return err
}

// hasPrefix reports whether the input continues with prefix.
func (k *skipper) hasPrefix(prefix string) (bool, error) {
	s := k.src
	for s.end-s.pos < len(prefix) {
		if !bytes.HasPrefix([]byte(prefix), s.buf[s.pos:s.end]) {
			return false, nil
		}
		if err := k.fill(); err != nil {
			return false, err
		}
	}
	return string(s.buf[s.pos:s.pos+len(prefix)]) == prefix, nil
}

// skipPast moves behind the next occurrence of pattern.
func (k *skipper) skipPast(pattern string) error {
	s := k.src
	for {
		w := s.buf[s.pos:s.end]
		if i := bytes.Index(w, []byte(pattern)); i >= 0 {
			s.pos += i + len(pattern)
			return nil
		}
		// Keep what may be the start of the pattern.
		s.pos = max(s.pos, s.end-len(pattern)+1)
		if err := k.fill(); err != nil {
			return err
		}
	}
}

// skip moves to the end tag that closes the element at the given depth. XML
// allows a raw "<" outside of markup in comments, CDATA sections and
// processing instructions alone, so any other "<" starts a tag.
func (k *skipper) skip(depth int) error {
	s, limit := k.src, k.d.maxToken
	for {
		k.d.lr.limitToken(limit)
		i := bytes.IndexByte(s.buf[s.pos:s.end], '<')
		for i < 0 {
			s.pos = s.end
			if err := k.fill(); err != nil {
				return err
			}
			i = bytes.IndexByte(s.buf[s.pos:s.end], '<')
		}
		if i > 0 {
			s.pos += i
			k.d.lr.limitToken(limit) // the text node ends here
		}
		if s.end-s.pos < 2 {
			if err := k.fill(); err != nil {
				return err
			}
		}
		var err error
		switch s.buf[s.pos+1] {
		case '/':
			if len(k.d.open) == depth {
				return nil
			}
			s.pos += 2
			err = k.endTag()
		case '?':
			s.pos += 2
			err = k.skipPast("?>")
		case '!':
			err = k.commentOrCDATA()
		default:
			s.pos++
			err = k.startTag()
		}
		if err != nil {
			return err
		}
	}
}

// commentOrCDATA consumes a comment or a CDATA section.
func (k *skipper) commentOrCDATA() error {
	if ok, err := k.hasPrefix("<!--"); err != nil {
		return err
	} else if ok {
		k.src.pos += len("<!--")
		return k.skipPast("-->")
	}
	if ok, err := k.hasPrefix("<![CDATA["); err != nil {
		return err
	} else if ok {
		k.src.pos += len("<![CDATA[")
		err := k.skipPast("]]>")
		if err == io.EOF {
			err = k.syntaxError("unexpected EOF in CDATA section")
		}
		return err
	}
	k.src.pos++ // anything else is malformed inside an element
	return nil
}

// name appends the element name at the current position to names.
func (k *skipper) name() error {
	s := k.src
	for {
		for i, b := range s.buf[s.pos:s.end] {
			switch b {
			case '>', '/', ' ', '\t', '\r', '\n':
				k.names = append(k.names, s.buf[s.pos:s.pos+i]...)
				s.pos += i
				return nil
			}
		}
		k.names = append(k.names, s.buf[s.pos:s.end]...)
		s.pos = s.end
		if err := k.fill(); err != nil {
			return err
		}
	}
}

// startTag consumes a start tag behind its "<" and records the element as
// open, unless the tag closes it.
func (k *skipper) startTag() error {
	from := len(k.names)
	if err := k.name(); err != nil {
		return err
	}
	local := k.names[from:]
	if i := bytes.IndexByte(local, ':'); i >= 0 {
		local = local[i+1:]
	}
	declared, closed, err := k.attributes()
	if err != nil {
		return err
	}
	if err := k.d.openElement(int64(len(local)) + stackEntryBytes + declared); err != nil {
		return err
	}
	if closed {
		k.names = k.names[:from]
		k.d.closeElement()
		return nil
	}
	k.ends = append(k.ends, len(k.names))
	return nil
}

// attributes consumes a start tag behind the element name. It returns what
// openElementBytes counts for the namespace declarations among the
// attributes, and whether the tag closes the element.
func (k *skipper) attributes() (declared int64, closed bool, err error) {
	const xmlns = "xmlns"
	var (
		s       = k.src
		quote   byte // open quote, or 0
		last    byte // last byte outside of quotes
		nameLen int  // length of the current attribute name
		match   int  // bytes of the name that match xmlns
		local   int64
		value   int64
	)
	for {
		w := s.buf[s.pos:s.end]
		for i := 0; i < len(w); i++ {
			b := w[i]
			if quote != 0 {
				n := bytes.IndexByte(w[i:], quote)
				if n < 0 {
					value += int64(len(w) - i)
					break
				}
				value += int64(n)
				i += n
				quote = 0
				if match == len(xmlns) {
					declared += local + value + stackEntryBytes
				}
				nameLen, match = 0, 0
				last = '"'
				continue
			}
			switch b {
			case '>':
				s.pos += i + 1
				return declared, last == '/', nil
			case '"', '\'':
				quote, value = b, 0
			case ' ', '\t', '\r', '\n', '=', '/':
			case ':':
				if match == len(xmlns) && nameLen == len(xmlns) {
					local = 0 // xmlns:prefix keeps the prefix
				}
				nameLen++
			default:
				if nameLen < len(xmlns) && match == nameLen && b == xmlns[nameLen] {
					match++
				} else if nameLen == len(xmlns) {
					match = 0 // a longer name, such as xmlnsfoo
				}
				if nameLen == 0 {
					local = 0
				}
				nameLen++
				local++
			}
			last = b
		}
		s.pos = s.end
		if err := k.fill(); err != nil {
			return 0, false, err
		}
	}
}

// endTag consumes an end tag behind its "</" and closes the innermost open
// element, which must have the same name.
func (k *skipper) endTag() error {
	end := k.ends[len(k.ends)-1]
	from := 0
	if n := len(k.ends); n > 1 {
		from = k.ends[n-2]
	}
	if err := k.name(); err != nil {
		return err
	}
	if start, name := k.names[from:end], k.names[end:]; !bytes.Equal(start, name) {
		return k.syntaxError(fmt.Sprintf("element <%s> closed by </%s>", start, name))
	}
	k.names, k.ends = k.names[:from], k.ends[:len(k.ends)-1]
	k.d.closeElement()
	return k.skipPast(">")
}
