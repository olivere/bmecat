package bmecat_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivere/bmecat"
	"github.com/olivere/bmecat/bmecat12"
	"github.com/olivere/bmecat/bmecat2005"
)

// generatedDoc is an io.ReadSeeker over head, n repetitions of fill, and
// tail. It generates the bytes as they are read, so a test can feed a
// gigabyte-sized document without holding it in memory.
type generatedDoc struct {
	head, fill, tail string
	n                int64 // repetitions of fill
	off              int64
}

// newGeneratedDoc splits tmpl at its "@@" marker and puts fill there,
// repeated until it covers at least size bytes.
func newGeneratedDoc(t *testing.T, tmpl, fill string, size int64) *generatedDoc {
	t.Helper()
	head, tail, ok := strings.Cut(tmpl, "@@")
	if !ok {
		t.Fatal("template has no @@ marker")
	}
	return &generatedDoc{head: head, fill: fill, tail: tail, n: (size + int64(len(fill)) - 1) / int64(len(fill))}
}

func (d *generatedDoc) size() int64 {
	return int64(len(d.head)) + d.n*int64(len(d.fill)) + int64(len(d.tail))
}

// chunkAt returns the bytes from off to the end of the part off falls in.
func (d *generatedDoc) chunkAt(off int64) string {
	head, body := int64(len(d.head)), d.n*int64(len(d.fill))
	switch {
	case off < head:
		return d.head[off:]
	case off < head+body:
		s := d.fill[(off-head)%int64(len(d.fill)):]
		return s[:min(int64(len(s)), head+body-off)]
	case off < d.size():
		return d.tail[off-head-body:]
	default:
		return ""
	}
}

func (d *generatedDoc) Read(p []byte) (int, error) {
	var n int
	for n < len(p) {
		chunk := d.chunkAt(d.off)
		if chunk == "" {
			break
		}
		k := copy(p[n:], chunk)
		n += k
		d.off += int64(k)
	}
	if n == 0 && len(p) > 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (d *generatedDoc) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += d.off
	case io.SeekEnd:
		offset += d.size()
	default:
		return 0, errors.New("generatedDoc: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("generatedDoc: negative position")
	}
	d.off = offset
	return offset, nil
}

const utf8Decl = `<?xml version="1.0" encoding="UTF-8"?>`

// doc2005 builds a one-product BMEcat 2005 catalog. before goes ahead of the
// root element, rootAttrs into its start tag, header at the start of HEADER
// and details at the end of PRODUCT_DETAILS.
func doc2005(before, rootAttrs, header, details string) string {
	return before + `<BMECAT version="2005"` + rootAttrs + `><HEADER>` + header +
		`<CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER>` +
		`<T_NEW_CATALOG><PRODUCT><SUPPLIER_PID>1</SUPPLIER_PID><PRODUCT_DETAILS><DESCRIPTION_SHORT>Widget</DESCRIPTION_SHORT>` +
		details + `</PRODUCT_DETAILS></PRODUCT></T_NEW_CATALOG></BMECAT>`
}

// doc12 builds a one-article BMEcat 1.2 catalog. articleAttrs goes into the
// ARTICLE start tag and details at the end of ARTICLE_DETAILS.
func doc12(articleAttrs, details string) string {
	return utf8Decl + `<BMECAT version="1.2"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER>` +
		`<T_NEW_CATALOG><ARTICLE` + articleAttrs + `><SUPPLIER_AID>1</SUPPLIER_AID><ARTICLE_DETAILS><DESCRIPTION_SHORT>Widget</DESCRIPTION_SHORT>` +
		details + `</ARTICLE_DETAILS></ARTICLE></T_NEW_CATALOG></BMECAT>`
}

func totalAlloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

// text is a run of plain characters for filling a text node, comment, CDATA
// section, attribute value or processing instruction.
var text = strings.Repeat("a", 4096)

// TestReadLimitsHugeInput feeds 1 GiB tokens of each kind and documents that
// keep large or many elements open, with the default limits. Each read must
// fail with ErrLimitExceeded after reading about the limit, so the heap the
// reader allocates in total stays far below the input size.
func TestReadLimitsHugeInput(t *testing.T) {
	if testing.Short() {
		t.Skip("reads or allocates too much for the race detector")
	}
	const size = 1 << 30
	tests := []struct {
		name   string
		tmpl   string
		fill   string // text when empty
		size   int64  // 1 GiB when zero
		alloc  int64  // allowed total allocation; 128 MiB when zero
		detect string // "version" or "transaction" when detection must fail too
		want   string
	}{
		{
			name:   "comment before the root element",
			tmpl:   doc2005(utf8Decl+"<!--@@-->", "", "", ""),
			detect: "version",
			want:   "an XML token",
		},
		{
			name:   "processing instruction before the root element",
			tmpl:   doc2005(utf8Decl+"<?pi @@?>", "", "", ""),
			detect: "version",
			want:   "an XML token",
		},
		{
			name:   "directive before the root element",
			tmpl:   doc2005(utf8Decl+`<!DOCTYPE BMECAT SYSTEM "@@">`, "", "", ""),
			detect: "version",
			want:   "an XML token",
		},
		{
			name:   "attribute value on the root element",
			tmpl:   doc2005(utf8Decl, ` x="@@"`, "", ""),
			detect: "version",
			want:   "an XML token",
		},
		{
			name:   "CDATA section in the header",
			tmpl:   doc2005(utf8Decl, "", "<![CDATA[@@]]>", ""),
			detect: "transaction",
			want:   "an XML token",
		},
		{
			name: "text node in a 2005 product",
			tmpl: doc2005(utf8Decl, "", "", "<DESCRIPTION_LONG>@@</DESCRIPTION_LONG>"),
			want: "an XML token",
		},
		{
			name: "text node in a 2005 product with a charset decoder",
			tmpl: doc2005(`<?xml version="1.0" encoding="ISO-8859-1"?>`, "", "", "<DESCRIPTION_LONG>@@</DESCRIPTION_LONG>"),
			want: "an XML token",
		},
		{
			name: "text node in a 1.2 article",
			tmpl: doc12("", "<DESCRIPTION_LONG>@@</DESCRIPTION_LONG>"),
			want: "an XML token",
		},
		{
			name: "comment in a 1.2 article",
			tmpl: doc12("", "<!--@@-->"),
			want: "an XML token",
		},
		{
			name: "attribute value on a 1.2 article",
			tmpl: doc12(` mode="@@"`, ""),
			want: "an XML token",
		},
		{
			name: "start tags nested in a 2005 product",
			tmpl: doc2005(utf8Decl, "", "", "@@"),
			fill: "<a>",
			want: "elements nest deeper than 10000 levels",
		},
		{
			name: "start tags with long names nested in a 2005 product",
			tmpl: doc2005(utf8Decl, "", "", "@@"),
			fill: "<" + strings.Repeat("n", 4<<20) + ">",
			size: 128 * (4<<20 + 2),
			want: "the open elements take more than 8388608 bytes",
		},
		{
			name: "namespace declarations of nested elements in a 2005 product",
			tmpl: doc2005(utf8Decl, "", "", "@@"),
			fill: "<e" + strings.Repeat(` xmlns:a=""`, (4<<20)/11) + ">",
			// encoding/xml allocates about 32 bytes for every input byte of
			// a start tag made of namespace declarations before Token
			// returns it.
			alloc: 256 << 20,
			want:  "the open elements take more than 8388608 bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := newGeneratedDoc(t, tt.tmpl, cmp.Or(tt.fill, text), cmp.Or(tt.size, size))

			before := totalAlloc()
			err := bmecat.NewReader(doc).Do(context.Background(), &collector{})
			allocated := totalAlloc() - before

			if !errors.Is(err, bmecat.ErrLimitExceeded) {
				t.Fatalf("want ErrLimitExceeded, have %v", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want error about %q, have %v", tt.want, err)
			}
			t.Logf("allocated %d MiB in total for a %d MiB document", allocated>>20, doc.size()>>20)
			if maxAlloc := uint64(cmp.Or(tt.alloc, 128<<20)); allocated > maxAlloc {
				t.Errorf("allocated %d MiB for a %d MiB document, want at most %d MiB", allocated>>20, doc.size()>>20, maxAlloc>>20)
			}

			var detectErr error
			switch tt.detect {
			case "version":
				_, detectErr = bmecat.NewReader(doc).DetectVersion()
			case "transaction":
				_, detectErr = bmecat.NewReader(doc).DetectTransaction()
			default:
				return
			}
			if !errors.Is(detectErr, bmecat.ErrLimitExceeded) {
				t.Errorf("Detect%s: want ErrLimitExceeded, have %v", strings.ToUpper(tt.detect[:1])+tt.detect[1:], detectErr)
			}
		})
	}
}

// TestReadLimitsManySmallChildren feeds a product made of small elements
// that is 1 MiB over the default element limit. Each token is small, so only
// the element limit can stop it.
func TestReadLimitsManySmallChildren(t *testing.T) {
	if testing.Short() {
		t.Skip("reads or allocates too much for the race detector")
	}
	const size = bmecat.DefaultMaxElementBytes + 1<<20
	tests := []struct {
		name string
		tmpl string
		fill string
		want string
	}{
		{name: "2005 keywords", tmpl: doc2005(utf8Decl, "", "", "@@"), fill: "<KEYWORD>k</KEYWORD>", want: "element PRODUCT"},
		{name: "1.2 keywords", tmpl: doc12("", "@@"), fill: "<KEYWORD>k</KEYWORD>", want: "element ARTICLE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &collector{}
			err := bmecat.NewReader(newGeneratedDoc(t, tt.tmpl, tt.fill, size)).Do(context.Background(), c)
			if !errors.Is(err, bmecat.ErrLimitExceeded) {
				t.Fatalf("want ErrLimitExceeded, have %v", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want error about %q, have %v", tt.want, err)
			}
			if len(c.products) != 0 {
				t.Errorf("want no product handled, have %d", len(c.products))
			}
		})
	}
}

// TestReadLimitsOptions checks that WithMaxTokenBytes and WithMaxElementBytes
// replace the defaults, and that a token or element at its limit still
// parses, including through a charset decoder that reads ahead.
func TestReadLimitsOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("reads or allocates too much for the race detector")
	}
	const limit = 1 << 20
	latin1Decl := `<?xml version="1.0" encoding="ISO-8859-1"?>`
	description := doc2005(utf8Decl, "", "", "<DESCRIPTION_LONG>@@</DESCRIPTION_LONG>")
	keywords := doc2005(utf8Decl, "", "", "@@")
	tests := []struct {
		name     string
		tmpl     string
		fill     string
		size     int64
		opts     []bmecat.ReaderOption
		wantErr  string // empty when the read must succeed
		wantDesc int    // runes in DESCRIPTION_LONG on success
		wantKeys int    // keywords on success
	}{
		{
			name:     "token at the token limit",
			tmpl:     description,
			fill:     text,
			size:     limit,
			opts:     []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(limit)},
			wantDesc: limit,
		},
		{
			name:     "token at the token limit through a charset decoder",
			tmpl:     doc2005(latin1Decl, "", "", "<DESCRIPTION_LONG>@@</DESCRIPTION_LONG>"),
			fill:     strings.Repeat("\xe4", 4096), // ä, two bytes in UTF-8
			size:     limit,
			opts:     []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(limit)},
			wantDesc: limit,
		},
		{
			name:    "token over the token limit",
			tmpl:    description,
			fill:    text,
			size:    2 * limit,
			opts:    []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(limit)},
			wantErr: "an XML token is larger than 1048576 bytes",
		},
		{
			name:    "token over the element limit",
			tmpl:    description,
			fill:    text,
			size:    2 * limit,
			opts:    []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(-1), bmecat.WithMaxElementBytes(limit)},
			wantErr: "element PRODUCT is larger than 1048576 bytes",
		},
		{
			name:     "element at the element limit",
			tmpl:     keywords,
			fill:     "<KEYWORD>k</KEYWORD>",
			size:     limit,
			opts:     []bmecat.ReaderOption{bmecat.WithMaxElementBytes(limit)},
			wantKeys: (limit + len("<KEYWORD>k</KEYWORD>") - 1) / len("<KEYWORD>k</KEYWORD>"),
		},
		{
			name:    "element over the element limit",
			tmpl:    keywords,
			fill:    "<KEYWORD>k</KEYWORD>",
			size:    2 * limit,
			opts:    []bmecat.ReaderOption{bmecat.WithMaxElementBytes(limit)},
			wantErr: "element PRODUCT is larger than 1048576 bytes",
		},
		{
			name:    "element over the default with the element limit set to 0",
			tmpl:    keywords,
			fill:    "<KEYWORD>k</KEYWORD>",
			size:    bmecat.DefaultMaxElementBytes + 1<<20,
			opts:    []bmecat.ReaderOption{bmecat.WithMaxElementBytes(0)},
			wantErr: "element PRODUCT is larger than 8388608 bytes",
		},
		{
			name:    "token over the default with the token limit set to 0",
			tmpl:    description,
			fill:    text,
			size:    bmecat.DefaultMaxTokenBytes + 1<<20,
			opts:    []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(0), bmecat.WithMaxElementBytes(-1)},
			wantErr: "an XML token is larger than 8388608 bytes",
		},
		{
			name:     "token over the defaults with both limits removed",
			tmpl:     description,
			fill:     text,
			size:     max(bmecat.DefaultMaxTokenBytes, bmecat.DefaultMaxElementBytes) + 1<<20,
			opts:     []bmecat.ReaderOption{bmecat.WithMaxTokenBytes(-1), bmecat.WithMaxElementBytes(-1)},
			wantDesc: int(max(bmecat.DefaultMaxTokenBytes, bmecat.DefaultMaxElementBytes) + 1<<20),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &collector{}
			err := bmecat.NewReader(newGeneratedDoc(t, tt.tmpl, tt.fill, tt.size), tt.opts...).Do(context.Background(), c)
			if tt.wantErr != "" {
				if !errors.Is(err, bmecat.ErrLimitExceeded) {
					t.Fatalf("want ErrLimitExceeded, have %v", err)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("want error containing %q, have %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("want no error, have %v", err)
			}
			if len(c.products) != 1 {
				t.Fatalf("want 1 product, have %d", len(c.products))
			}
			p := c.products[0]
			if have := utf8.RuneCountInString(p.DescriptionLong.Value()); have != tt.wantDesc {
				t.Errorf("want %d runes in DESCRIPTION_LONG, have %d", tt.wantDesc, have)
			}
			if have := len(p.Keywords); have != tt.wantKeys {
				t.Errorf("want %d keywords, have %d", tt.wantKeys, have)
			}
		})
	}
}

// TestErrLimitExceededIsShared checks that the three packages export one
// value, so a caller's errors.Is check does not depend on the reader used.
func TestErrLimitExceededIsShared(t *testing.T) {
	if bmecat.ErrLimitExceeded != bmecat12.ErrLimitExceeded || bmecat.ErrLimitExceeded != bmecat2005.ErrLimitExceeded {
		t.Fatal("want bmecat, bmecat12 and bmecat2005 to export the same ErrLimitExceeded")
	}
}

// groupMapDoc builds a 2005 catalog with one product and n mappings of it to
// distinct catalog groups.
func groupMapDoc(n int) string {
	var b strings.Builder
	b.WriteString(utf8Decl + `<BMECAT version="2005"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER>`)
	b.WriteString(`<T_NEW_CATALOG><PRODUCT><SUPPLIER_PID>1</SUPPLIER_PID><PRODUCT_DETAILS><DESCRIPTION_SHORT>Widget</DESCRIPTION_SHORT></PRODUCT_DETAILS></PRODUCT>`)
	for i := range n {
		fmt.Fprintf(&b, `<PRODUCT_TO_CATALOGGROUP_MAP><PROD_ID>1</PROD_ID><CATALOG_GROUP_ID>G%d</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>`, i)
		// Every mapping a second time: repeats cost nothing and are dropped.
		fmt.Fprintf(&b, `<PRODUCT_TO_CATALOGGROUP_MAP><PROD_ID>1</PROD_ID><CATALOG_GROUP_ID>G%d</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>`, i)
	}
	b.WriteString(`</T_NEW_CATALOG></BMECAT>`)
	return b.String()
}

func TestReadLimitsCatalogGroupMap(t *testing.T) {
	const mappings = 1000 // about 250 KB of map
	tests := []struct {
		name    string
		opts    []bmecat.ReaderOption
		wantErr bool
	}{
		{name: "default"},
		{name: "budget too small", opts: []bmecat.ReaderOption{bmecat.WithMaxCatalogGroupMapBytes(64 << 10)}, wantErr: true},
		{name: "0 restores the default", opts: []bmecat.ReaderOption{bmecat.WithMaxCatalogGroupMapBytes(64 << 10), bmecat.WithMaxCatalogGroupMapBytes(0)}},
		{name: "budget removed", opts: []bmecat.ReaderOption{bmecat.WithMaxCatalogGroupMapBytes(-1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &collector{}
			err := bmecat.NewReader(strings.NewReader(groupMapDoc(mappings)), tt.opts...).Do(context.Background(), c)
			if tt.wantErr {
				if !errors.Is(err, bmecat.ErrLimitExceeded) {
					t.Fatalf("want ErrLimitExceeded, have %v", err)
				}
				if !strings.Contains(err.Error(), "product-to-group mappings take more than 65536 bytes") {
					t.Errorf("want error about the mappings, have %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("want no error, have %v", err)
			}
			if len(c.products) != 1 {
				t.Fatalf("want 1 product, have %d", len(c.products))
			}
			ids := c.products[0].CatalogGroupIDs
			if len(ids) != mappings || ids[0] != "G0" || ids[mappings-1] != fmt.Sprintf("G%d", mappings-1) {
				t.Errorf("want groups G0 to G%d once each in document order, have %d starting %q", mappings-1, len(ids), ids[0])
			}
		})
	}
}

// heapHandler records the live heap when the reader hands it the header. The
// header comes after the reader collected the product-to-group mappings and
// before any product, so the heap then holds the mappings.
type heapHandler struct{ heap uint64 }

func (h *heapHandler) HandleHeader(*bmecat.Header) error {
	h.heap = liveHeap()
	return nil
}

func liveHeap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// TestReadLimitsCatalogGroupMapLongIDs maps a product to many groups, or a
// group to many products, through 1 MiB IDs. The reader keeps each distinct ID
// once, so both stay within the budget, and only different long IDs exceed it.
func TestReadLimitsCatalogGroupMapLongIDs(t *testing.T) {
	if testing.Short() {
		t.Skip("reads or allocates too much for the race detector")
	}
	const (
		budget   = 4 << 20
		mappings = 16
		// The live heap besides the mappings: decoder buffers, the header.
		slack = 1 << 20
	)
	id := strings.Repeat("I", 1<<20)
	versions := []struct {
		name, head, mapping, tail string // mapping formats product and group ID
	}{
		{
			name:    "BMEcat 1.2",
			head:    utf8Decl + `<BMECAT version="1.2"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER><T_NEW_CATALOG>`,
			mapping: `<ARTICLE_TO_CATALOGGROUP_MAP><ART_ID>%s</ART_ID><CATALOG_GROUP_ID>%s</CATALOG_GROUP_ID></ARTICLE_TO_CATALOGGROUP_MAP>`,
			tail:    `</T_NEW_CATALOG></BMECAT>`,
		},
		{
			name:    "BMEcat 2005",
			head:    utf8Decl + `<BMECAT version="2005"><HEADER><CATALOG><LANGUAGE>deu</LANGUAGE><CATALOG_ID>C</CATALOG_ID><CATALOG_VERSION>1</CATALOG_VERSION></CATALOG></HEADER><T_NEW_CATALOG>`,
			mapping: `<PRODUCT_TO_CATALOGGROUP_MAP><PROD_ID>%s</PROD_ID><CATALOG_GROUP_ID>%s</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>`,
			tail:    `</T_NEW_CATALOG></BMECAT>`,
		},
	}
	tests := []struct {
		name    string
		pair    func(i int) (product, group string)
		wantErr bool
	}{
		{name: "long product ID", pair: func(i int) (string, string) { return id, fmt.Sprintf("G%d", i) }},
		{name: "long group ID", pair: func(i int) (string, string) { return fmt.Sprintf("P%d", i), id }},
		{name: "different long group IDs", pair: func(i int) (string, string) { return "P", fmt.Sprintf("G%d", i) + id }, wantErr: true},
	}
	for _, v := range versions {
		for _, tt := range tests {
			t.Run(v.name+", "+tt.name, func(t *testing.T) {
				var b strings.Builder
				b.WriteString(v.head)
				for i := range mappings {
					product, group := tt.pair(i)
					fmt.Fprintf(&b, v.mapping, product, group)
				}
				b.WriteString(v.tail)
				doc := strings.NewReader(b.String())

				h := &heapHandler{}
				before := liveHeap()
				err := bmecat.NewReader(doc, bmecat.WithMaxCatalogGroupMapBytes(budget)).Do(context.Background(), h)
				if tt.wantErr {
					if !errors.Is(err, bmecat.ErrLimitExceeded) {
						t.Fatalf("want ErrLimitExceeded, have %v", err)
					}
					return
				}
				if err != nil {
					t.Fatalf("want no error, have %v", err)
				}
				live := int64(h.heap) - int64(before)
				t.Logf("live heap of %d mappings: %d KiB", mappings, live>>10)
				if live > budget+slack {
					t.Errorf("want at most %d MiB of live heap under a %d MiB budget, have %d MiB", (budget+slack)>>20, budget>>20, live>>20)
				}
			})
		}
	}
}
