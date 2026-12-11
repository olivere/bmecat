package internal

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLimitReader(t *testing.T) {
	tests := []struct {
		name    string
		max     int64
		element string
		size    int // bytes available and read
		wantErr string
	}{
		{name: "token at limit", max: 1 << 10, size: 1 << 10},
		{name: "token within read-ahead", max: 1 << 10, size: 1<<10 + readAhead},
		{name: "token past read-ahead", max: 1 << 10, size: 1<<10 + readAhead + 1, wantErr: "bmecat: read limit exceeded: an XML token is larger than 1024 bytes"},
		{name: "element past read-ahead", max: 1 << 10, element: "PRODUCT", size: 1<<10 + 2*readAhead, wantErr: "bmecat: read limit exceeded: element PRODUCT is larger than 1024 bytes"},
		{name: "zero is unlimited", max: 0, size: 4 * readAhead},
		{name: "negative is unlimited", max: -1, size: 4 * readAhead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lr := &limitReader{r: strings.NewReader(strings.Repeat("x", tt.size))}
			lr.limit(tt.max, tt.element)
			// Read in small chunks so the budget check runs between reads.
			n, err := io.CopyBuffer(io.Discard, lr, make([]byte, 512))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want no error, have %v", err)
				}
				if n != int64(tt.size) {
					t.Fatalf("want %d bytes, have %d", tt.size, n)
				}
				return
			}
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("want ErrLimitExceeded, have %v", err)
			}
			if have := err.Error(); have != tt.wantErr {
				t.Errorf("want error %q, have %q", tt.wantErr, have)
			}
		})
	}
}

// TestLimitReaderReset checks that each call to limit starts a fresh budget,
// so many small tokens never add up to a failure.
func TestLimitReaderReset(t *testing.T) {
	const max = 100
	lr := &limitReader{r: strings.NewReader(strings.Repeat("x", 10*(max+readAhead)))}
	buf := make([]byte, max)
	for i := range 10 * (max + readAhead) / max {
		lr.limit(max, "")
		if _, err := io.ReadFull(lr, buf); err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
	}
}

func TestDecoderDepth(t *testing.T) {
	tests := []struct {
		name    string
		depth   int
		wantErr bool
	}{
		{name: "at the limit", depth: MaxDepth},
		{name: "over the limit", depth: MaxDepth + 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := strings.Repeat("<a>", tt.depth) + strings.Repeat("</a>", tt.depth)
			dec := NewDecoder(strings.NewReader(doc), nil, DefaultMaxTokenBytes, DefaultMaxElementBytes)
			var err error
			for err == nil {
				_, err = dec.Token()
			}
			if tt.wantErr {
				if !errors.Is(err, ErrLimitExceeded) {
					t.Fatalf("want ErrLimitExceeded, have %v", err)
				}
				return
			}
			if err != io.EOF {
				t.Fatalf("want io.EOF, have %v", err)
			}
		})
	}
}

// TestDecoderDepthAfterWholeElements checks that elements consumed by
// DecodeElement or Skip close the depth Token opened for them, so a long run
// of sibling elements never counts as nesting.
func TestDecoderDepthAfterWholeElements(t *testing.T) {
	doc := "<root>" + strings.Repeat("<d><x/></d><s><x/></s>", MaxDepth) + "</root>"
	dec := NewDecoder(strings.NewReader(doc), nil, DefaultMaxTokenBytes, DefaultMaxElementBytes)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "d":
			var v struct{}
			err = dec.DecodeElement(&v, &se)
		case "s":
			err = dec.Skip(se.Name.Local)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if dec.depth != 0 {
		t.Errorf("want depth 0 at the end, have %d", dec.depth)
	}
}
