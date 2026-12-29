package internal

import (
	"encoding/xml"
	"strings"
	"testing"
	"unicode"
)

func TestIsNameSuffix(t *testing.T) {
	for s, want := range map[string]bool{
		"": true, "SYSTEM.CUSTOM_FIELD-1": true, "1x": true, "größe": true, "尺寸": true,
		"a b": false, "a>": false, "a/": false, "a<b": false, `a="1"`: false, "a\n": false, "a\x00": false, "a\xff": false,
	} {
		if have := IsNameSuffix(s); have != want {
			t.Errorf("IsNameSuffix(%q) = %v", s, have)
		}
	}
}

// TestIsNameSuffixAcceptsWhatXMLReads checks that every name encoding/xml reads
// can be written again.
func TestIsNameSuffixAcceptsWhatXMLReads(t *testing.T) {
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r < 0xE000 || strings.ContainsRune(" \t\r\n/>", r) || IsNameSuffix(string(r)) {
			continue
		}
		if _, err := xml.NewDecoder(strings.NewReader("<x" + string(r) + ">")).Token(); err == nil {
			t.Errorf("encoding/xml reads %U in a name, IsNameSuffix rejects it", r)
		}
	}
}
