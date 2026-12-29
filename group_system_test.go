package bmecat_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
)

// systemHandler records the systems and the order of the calls.
type systemHandler struct {
	catalog []*bmecat.CatalogGroupSystem
	classif []*bmecat.ClassificationSystem
	calls   []string
	err     error // returned for each catalog group system
}

func (h *systemHandler) HandleCatalogGroupSystem(cs *bmecat.CatalogGroupSystem) error {
	h.catalog = append(h.catalog, cs)
	h.calls = append(h.calls, "catalog system "+cs.ID)
	return h.err
}

func (h *systemHandler) HandleCatalogGroup(g *bmecat.CatalogGroup) error {
	h.calls = append(h.calls, "catalog group "+g.ID)
	return nil
}

func (h *systemHandler) HandleClassificationSystem(cs *bmecat.ClassificationSystem) error {
	h.classif = append(h.classif, cs)
	h.calls = append(h.calls, "classification system "+cs.Name)
	return nil
}

func (h *systemHandler) HandleClassificationGroup(g *bmecat.ClassificationGroup) error {
	h.calls = append(h.calls, "classification group "+g.ID)
	return nil
}

func systemDoc(version, content string) string {
	return fmt.Sprintf(`<BMECAT version=%q><HEADER></HEADER><T_NEW_CATALOG>%s</T_NEW_CATALOG></BMECAT>`, version, content)
}

func readSystems(doc string, opts ...bmecat.ReaderOption) (*systemHandler, error) {
	h := &systemHandler{}
	return h, bmecat.NewReader(strings.NewReader(doc), opts...).Do(context.Background(), h)
}

// TestReadGroupSystemsRoundTrip reads back every field the writer writes.
func TestReadGroupSystemsRoundTrip(t *testing.T) {
	for _, version := range []bmecat.Version{bmecat.Version12, bmecat.Version2005} {
		t.Run(version.String(), func(t *testing.T) {
			tree := fullCatalogGroupSystem()
			classif := &bmecat.ClassificationSystem{
				Name: "udf-1.0", FullName: bmecat.Localized("Full"), Version: "1.0",
				Description: bmecat.Localized("About"), Levels: 2,
				LevelNames: []*bmecat.ClassificationSystemLevelName{{Level: 1, Name: "Top"}, {Level: 2, Name: "Leaf"}},
				Groups:     []*bmecat.ClassificationGroup{{ID: "c1", Name: bmecat.Localized("C1"), Type: "leaf"}},
			}
			var buf bytes.Buffer
			err := bmecat.NewWriter(&buf, bmecat.WithVersion(version),
				bmecat.WithCatalogGroupSystem(tree), bmecat.WithClassificationSystem(classif)).
				Do(context.Background(), &sliceCatalogWriter{header: fullHeader(), products: []*bmecat.Product{fullProduct()}})
			if err != nil {
				t.Fatal(err)
			}
			h, err := readSystems(buf.String())
			if err != nil {
				t.Fatal(err)
			}
			tree.Groups, classif.Groups = nil, nil
			if want := []*bmecat.CatalogGroupSystem{tree}; !reflect.DeepEqual(want, h.catalog) {
				t.Errorf("catalog group systems = %+v", h.catalog)
			}
			if want := []*bmecat.ClassificationSystem{classif}; !reflect.DeepEqual(want, h.classif) {
				t.Errorf("classification systems = %+v", h.classif)
			}
		})
	}
}

// TestReadGroupSystems checks that each system comes before its groups and
// takes nothing from the elements around it.
func TestReadGroupSystems(t *testing.T) {
	doc := systemDoc("2005", `
<CLASSIFICATION_SYSTEM><CLASSIFICATION_SYSTEM_NAME>A</CLASSIFICATION_SYSTEM_NAME>
<CLASSIFICATION_SYSTEM_FULLNAME lang="deu">Eins</CLASSIFICATION_SYSTEM_FULLNAME>
<CLASSIFICATION_SYSTEM_FULLNAME lang="eng">One</CLASSIFICATION_SYSTEM_FULLNAME>
<CLASSIFICATION_GROUPS><CLASSIFICATION_GROUP><CLASSIFICATION_GROUP_ID>a</CLASSIFICATION_GROUP_ID></CLASSIFICATION_GROUP></CLASSIFICATION_GROUPS>
</CLASSIFICATION_SYSTEM>
<CLASSIFICATION_SYSTEM><CLASSIFICATION_SYSTEM_NAME>B</CLASSIFICATION_SYSTEM_NAME>
<CLASSIFICATION_GROUPS><CLASSIFICATION_GROUP><CLASSIFICATION_GROUP_ID>b</CLASSIFICATION_GROUP_ID></CLASSIFICATION_GROUP></CLASSIFICATION_GROUPS>
</CLASSIFICATION_SYSTEM>
<CATALOG_GROUP_SYSTEM><GROUP_SYSTEM_ID>T</GROUP_SYSTEM_ID>
<CATALOG_STRUCTURE type="root"><GROUP_ID>1</GROUP_ID><USER_DEFINED_EXTENSIONS>
<GROUP_SYSTEM_ID>nested</GROUP_SYSTEM_ID><CATALOG_GROUP_SYSTEM/></USER_DEFINED_EXTENSIONS></CATALOG_STRUCTURE>
<GROUP_SYSTEM_DESCRIPTION lang="deu">Baum</GROUP_SYSTEM_DESCRIPTION>
<GROUP_SYSTEM_DESCRIPTION lang="eng">Tree</GROUP_SYSTEM_DESCRIPTION>
</CATALOG_GROUP_SYSTEM>
<OTHER><GROUP_SYSTEM_ID>outside</GROUP_SYSTEM_ID></OTHER>
<CATALOG_GROUP_SYSTEM/>`)
	h, err := readSystems(doc)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"classification system A", "classification group a",
		"classification system B", "classification group b",
		"catalog system T", "catalog group 1", "catalog system ",
	}
	if !slices.Equal(want, h.calls) {
		t.Fatalf("want calls %q, have %q", want, h.calls)
	}
	if want := (bmecat.LocalizedStrings{{Lang: "deu", Value: "Eins"}, {Lang: "eng", Value: "One"}}); !slices.Equal(want, h.classif[0].FullName) {
		t.Errorf("FullName = %+v", h.classif[0].FullName)
	}
	if want := (bmecat.LocalizedStrings{{Lang: "deu", Value: "Baum"}, {Lang: "eng", Value: "Tree"}}); !slices.Equal(want, h.catalog[0].Description) {
		t.Errorf("Description = %+v", h.catalog[0].Description)
	}
}

// TestReadGroupSystemErrors checks that errors in a system's own fields only
// concern a handler that asks for the systems.
func TestReadGroupSystemErrors(t *testing.T) {
	name := "<GROUP_SYSTEM_NAME>" + strings.Repeat("x", 200) + "</GROUP_SYSTEM_NAME>"
	tests := []struct {
		name, content string
		limit         bool
	}{
		{"levels are no number", "<CLASSIFICATION_SYSTEM><CLASSIFICATION_SYSTEM_LEVELS>x</CLASSIFICATION_SYSTEM_LEVELS></CLASSIFICATION_SYSTEM>", false},
		{"many names", "<CATALOG_GROUP_SYSTEM>" + strings.Repeat(name, 10) + "</CATALOG_GROUP_SYSTEM>", true},
		{"many systems", strings.Repeat("<CATALOG_GROUP_SYSTEM/>", 100), true},
	}
	for _, version := range []string{"1.2", "2005"} {
		for _, tt := range tests {
			t.Run(version+" "+tt.name, func(t *testing.T) {
				doc := systemDoc(version, tt.content)
				h, err := readSystems(doc, bmecat.WithMaxElementBytes(1000))
				if err == nil || errors.Is(err, bmecat.ErrLimitExceeded) != tt.limit {
					t.Errorf("limit error %v, have %v", tt.limit, err)
				}
				if len(h.calls) > 0 {
					t.Errorf("want the error before any call, have %q", h.calls)
				}
				var other groupsAndProducts
				err = bmecat.NewReader(strings.NewReader(doc), bmecat.WithMaxElementBytes(1000)).Do(context.Background(), &other)
				if err != nil {
					t.Errorf("handler without systems: %v", err)
				}
			})
		}
	}
}

func TestReadGroupSystemHandlerError(t *testing.T) {
	for _, version := range []string{"1.2", "2005"} {
		h := &systemHandler{err: errors.New("stop")}
		doc := systemDoc(version, "<CATALOG_GROUP_SYSTEM><CATALOG_STRUCTURE/></CATALOG_GROUP_SYSTEM>")
		err := bmecat.NewReader(strings.NewReader(doc)).Do(context.Background(), h)
		if !errors.Is(err, h.err) || len(h.calls) != 1 {
			t.Errorf("%s: err %v, calls %q", version, err, h.calls)
		}
	}
}
