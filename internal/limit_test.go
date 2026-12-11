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
		name     string
		tokenMax int64
		elemMax  int64
		size     int // bytes available and read
		wantErr  string
	}{
		{name: "token at limit", tokenMax: 1 << 10, elemMax: -1, size: 1 << 10},
		{name: "token within read-ahead", tokenMax: 1 << 10, elemMax: -1, size: 1<<10 + readAhead},
		{name: "token past read-ahead", tokenMax: 1 << 10, elemMax: -1, size: 1<<10 + readAhead + 1, wantErr: "bmecat: read limit exceeded: an XML token is larger than 1024 bytes"},
		{name: "element past read-ahead", tokenMax: -1, elemMax: 1 << 10, size: 1<<10 + 2*readAhead, wantErr: "bmecat: read limit exceeded: element PRODUCT is larger than 1024 bytes"},
		{name: "negative is unlimited", tokenMax: -1, elemMax: -1, size: 4 * readAhead},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lr := &limitReader{r: strings.NewReader(strings.Repeat("x", tt.size))}
			lr.limitToken(tt.tokenMax)
			lr.limitElement(tt.elemMax, "PRODUCT")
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

// TestLimitReaderReset checks that each call to limitToken starts a fresh
// budget, so many small tokens never add up to a failure.
func TestLimitReaderReset(t *testing.T) {
	const max = 100
	lr := &limitReader{r: strings.NewReader(strings.Repeat("x", 10*(max+readAhead))), elemMax: -1}
	buf := make([]byte, max)
	for i := range 10 * (max + readAhead) / max {
		lr.limitToken(max)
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
	if len(dec.open) != 0 || dec.openBytes != 0 {
		t.Errorf("want no open elements at the end, have %d taking %d bytes", len(dec.open), dec.openBytes)
	}
}

// readAll reads doc through a Decoder with the given limits, decoding
// elements named "d" and skipping elements named "s" as a whole, and returns
// the first error other than io.EOF.
func readAll(doc string, maxToken, maxElement int64) error {
	dec := NewDecoder(strings.NewReader(doc), nil, maxToken, maxElement)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "d":
			var v struct {
				Text string `xml:",chardata"`
			}
			err = dec.DecodeElement(&v, &se)
		case "s":
			err = dec.Skip(se.Name.Local)
		}
		if err != nil {
			return err
		}
	}
}

func TestDecoderLimits(t *testing.T) {
	const limit = 1 << 10
	name := strings.Repeat("n", 400)
	nsDecls := strings.Repeat(` xmlns:a=""`, 20)
	big := strings.Repeat("x", limit+2*readAhead)
	tests := []struct {
		name       string
		doc        string
		maxElement int64
		wantErr    string // empty when the read must succeed
	}{
		{
			name:    "long names of nested elements",
			doc:     "<" + name + "1><" + name + "2><" + name + "3></" + name + "3></" + name + "2></" + name + "1>",
			wantErr: "the open elements take more than 1024 bytes",
		},
		{
			name: "long names of sibling elements",
			doc:  "<r><" + name + "1></" + name + "1><" + name + "2></" + name + "2><" + name + "3></" + name + "3></r>",
		},
		{
			name:    "namespace declarations of an open element",
			doc:     "<r" + nsDecls + "></r>",
			wantErr: "the open elements take more than 1024 bytes",
		},
		{
			name: "namespace declarations split over siblings",
			doc:  "<r><e" + nsDecls[:len(nsDecls)/2] + "/><e" + nsDecls[:len(nsDecls)/2] + "/></r>",
		},
		{
			name:       "token over the token limit in a skipped element",
			doc:        "<r><s>" + big + "</s></r>",
			maxElement: -1,
			wantErr:    "an XML token is larger than 1024 bytes",
		},
		{
			name:       "token in a decoded element counts against the element limit only",
			doc:        "<r><d>" + big + "</d></r>",
			maxElement: -1,
		},
		{
			name:       "decoded element over the element limit",
			doc:        "<r><d>" + big + "</d></r>",
			maxElement: limit,
			wantErr:    "element d is larger than 1024 bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := readAll(tt.doc, limit, tt.maxElement)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want no error, have %v", err)
				}
				return
			}
			if !errors.Is(err, ErrLimitExceeded) {
				t.Fatalf("want ErrLimitExceeded, have %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("want error containing %q, have %v", tt.wantErr, err)
			}
		})
	}
}
