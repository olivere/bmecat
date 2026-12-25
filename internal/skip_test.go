package internal

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"
)

// walk reads a document and returns the number of its outermost P elements and
// the error at the end, with the offset when it is io.EOF. It reads the content
// of the elements through Token, or skips it.
func walk(r io.Reader, skip bool, maxToken int64) string {
	d := NewDecoder(r, AutoCharsetReader, maxToken, -1)
	var n int
	for {
		t, err := d.Token()
		if err != nil {
			if err == io.EOF {
				return fmt.Sprintf("%d elements, offset %d: %v", n, d.InputOffset(), err)
			}
			return fmt.Sprintf("%d elements: %v", n, err)
		}
		se, ok := t.(xml.StartElement)
		if !ok || se.Name.Local != "P" {
			continue
		}
		n++
		if skip {
			err = d.SkipContent(context.Background())
		} else {
			err = d.Skip("P")
		}
		if err != nil {
			return fmt.Sprintf("%d elements: %v", n, err)
		}
	}
}

// skipContents are contents of an element that are easy to misread when
// looking for its end tag.
var skipContents = []string{
	``,
	`text > "quoted' text &amp; more`,
	"<a>\n</a>\r\n<b\n/>",
	`<P><P/></P><PP></PP><P.x></P.x>`,
	`<!-- </P> <P> ' " --><a/><!----><!-- - -->`,
	`<![CDATA[</P><P>]]]]>]]&gt;<![CDATA[]]>`,
	`<?pi </P> ? > ' ?><?a?>`,
	`<a x="/"></a><a x='/'/><a x="'>" y='">'/><a  x = "1" />`,
	`<x:a xmlns:x="u"><x:b></x:b ></x:a>`,
	`<ü>ä</ü>`,
	"<a>" + strings.Repeat("<b>long text</b>\n", 600) + "</a>",
	"<!--" + strings.Repeat("</P>\n", 1500) + "-->",
	`<a x="` + strings.Repeat("y>", 3000) + `"/>`,
}

// skipDocs returns documents with each of the contents.
func skipDocs() []string {
	var docs []string
	for _, c := range skipContents {
		docs = append(docs,
			"<r>\n<P>"+c+"</P>\n<P a='1'>"+c+"</P ><P/><P x='/'>1</P><m>2</m></r>",
			`<n:r xmlns:n="u"><n:P>`+c+"</n:P><P b='/'/></n:r>")
	}
	return docs
}

// TestSkipContent checks that skipping ends where reading through Token does,
// however the input is split into reads.
func TestSkipContent(t *testing.T) {
	for _, doc := range skipDocs() {
		want := walk(strings.NewReader(doc), false, -1)
		if !strings.HasSuffix(want, ": EOF") {
			t.Fatalf("test document is malformed: %s\n%.200s", want, doc)
		}
		for name, r := range map[string]io.Reader{
			"whole":    strings.NewReader(doc),
			"one byte": iotest.OneByteReader(strings.NewReader(doc)),
			"data err": iotest.DataErrReader(strings.NewReader(doc)),
			"latin1":   strings.NewReader(`<?xml version="1.0" encoding="ISO-8859-1"?>` + doc),
		} {
			want := want
			if name == "latin1" {
				want = walk(strings.NewReader(`<?xml version="1.0" encoding="ISO-8859-1"?>`+doc), false, -1)
				if !strings.HasSuffix(want, ": EOF") {
					continue // the UTF-8 name is no name in ISO-8859-1
				}
			}
			if have := walk(r, true, -1); have != want {
				t.Errorf("%s: want %q, have %q for\n%.200s", name, want, have, doc)
			}
		}
	}
}

// TestSkipContentTruncated cuts the documents off at every byte: skipping
// must report the same error, line included, as reading through Token.
func TestSkipContentTruncated(t *testing.T) {
	for _, doc := range skipDocs() {
		if len(doc) > 1000 {
			continue
		}
		for i := range doc {
			want := walk(strings.NewReader(doc[:i]), false, -1)
			if strings.Contains(want, "invalid UTF-8") {
				continue // cut inside a character, which skipping does not check
			}
			if have := walk(strings.NewReader(doc[:i]), true, -1); have != want {
				t.Errorf("want %q, have %q for\n%s", want, have, doc[:i])
			}
		}
	}
}

// TestSkipContentMismatch checks that tags that do not match are reported
// with the names and the line.
func TestSkipContentMismatch(t *testing.T) {
	for _, doc := range []string{
		"<r>\n<P>\n<a>\n</b></P></r>",
		"<r><P>\n<a><b></b></P></r>",
		"<r>\n<P>\n</a></P></r>",
		"<r>\n<P>\n\n</P>\n</x>",
		"<r><P>\n</P><P>" + strings.Repeat("<a>\n</a>", 2000) + "<c></P></r>",
	} {
		want := walk(strings.NewReader(doc), false, -1)
		if !strings.Contains(want, "closed by") {
			t.Fatalf("want a mismatch, have %q", want)
		}
		if have := walk(strings.NewReader(doc), true, -1); have != want {
			t.Errorf("want %q, have %q", want, have)
		}
	}
}

// TestSkipContentLimits checks that skipping fails with the same limit error
// as reading through Token.
func TestSkipContentLimits(t *testing.T) {
	const limit = 100 << 10
	big := strings.Repeat("y", 2*limit)
	for name, content := range map[string]string{
		"text":             big,
		"comment":          "<!--" + big + "-->",
		"CDATA":            "<![CDATA[" + big + "]]>",
		"instruction":      "<?pi " + big + "?>",
		"attribute":        `<a x="` + big + `"/>`,
		"name":             "<" + big + "/>",
		"depth":            strings.Repeat("<a>", MaxDepth),
		"open elements":    strings.Repeat("<a>", limit/stackEntryBytes+1),
		"open namespaces":  strings.Repeat(`<a xmlns:b="`+big[:1000]+`">`, limit/1000+1),
		"default ns":       strings.Repeat(`<a xmlns = '`+big[:1000]+`'>`, limit/1000+1),
		"many small texts": strings.Repeat("<a>text</a>", limit),
		"many attributes":  strings.Repeat(`<a>`+`<b xmlnsx="1" x:xmlns="2" y="3"/>`+`</a>`, limit/10),
	} {
		t.Run(name, func(t *testing.T) {
			maxToken := int64(limit)
			if name == "depth" {
				maxToken = -1
			}
			doc := "<r><P>" + content + "</P></r>"
			want := walk(strings.NewReader(doc), false, maxToken)
			if have := walk(strings.NewReader(doc), true, maxToken); have != want {
				t.Errorf("want %q, have %q", want, have)
			}
			if strings.HasPrefix(name, "many") != strings.HasSuffix(want, ": EOF") {
				t.Errorf("unexpected outcome %q", want)
			}
		})
	}
}

// TestSkipContentNamespaceBytes checks that skipping counts the same bytes for
// namespace declarations as openElementBytes.
func TestSkipContentNamespaceBytes(t *testing.T) {
	for _, tag := range []string{
		`<a>`,
		`<a/>`,
		`<a x="1" y='22'>`,
		`<a xmlns="u">`,
		`<a xmlns:pre="uri" xmlns='other' x="1"/>`,
		`<a x="xmlns" xmlns:x="xmlns='1'">`,
		`<a xmlnsx="1" xmln="2" x:xmlns="3" xmlns:xmlns="4" xxmlns="5">`,
		"<a\n\txmlns:b\n=\n\"long value\"\n>",
	} {
		tok, err := xml.NewDecoder(strings.NewReader(tag)).Token()
		if err != nil {
			t.Fatal(err)
		}
		d := NewDecoder(strings.NewReader(tag[2:]), nil, -1, -1)
		k := skipper{d: d, src: d.src, ctx: context.Background()}
		declared, closed, err := k.attributes()
		if err != nil {
			t.Fatal(err)
		}
		start := tok.(xml.StartElement)
		start.Name.Space = "" // SkipContent does not count it
		if want, have := openElementBytes(start), declared+stackEntryBytes+1; want != have {
			t.Errorf("%s: want %d bytes, have %d", tag, want, have)
		}
		if want := strings.HasSuffix(tag, "/>"); want != closed {
			t.Errorf("%s: want closed %v, have %v", tag, want, closed)
		}
	}
}

// TestSkipContentCanceled checks that a canceled context stops skipping a
// large element.
func TestSkipContentCanceled(t *testing.T) {
	d := NewDecoder(strings.NewReader("<P>"+strings.Repeat("<a/>", 10000)+"</P>"), nil, -1, -1)
	if _, err := d.Token(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.SkipContent(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("want context.Canceled, have %v", err)
	}
}

// directive matches "<!" that starts neither a comment nor a CDATA section.
// encoding/xml accepts such directives inside an element, XML does not.
var directive = regexp.MustCompile(`<!([^-\[]|-[^-]|\[[^C]|$)`)

// FuzzSkipContent checks that skipping accepts every document encoding/xml
// accepts, and finds the same elements in it.
func FuzzSkipContent(f *testing.F) {
	for _, doc := range skipDocs() {
		f.Add([]byte(doc))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		if directive.Match(doc) || bytes.Contains(doc, []byte("<?xml")) {
			t.Skip()
		}
		want := walk(bytes.NewReader(doc), false, -1)
		if !strings.HasSuffix(want, ": EOF") {
			t.Skip()
		}
		if have := walk(bytes.NewReader(doc), true, -1); have != want {
			t.Errorf("want %q, have %q", want, have)
		}
	})
}
