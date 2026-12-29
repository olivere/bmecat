package bmecat_test

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strings"
	"testing"

	"github.com/olivere/bmecat"
	"github.com/olivere/bmecat/bmecat12"
	"github.com/olivere/bmecat/bmecat2005"
)

// TestReadRemovedCatalogGroups reads a product update that moves a product
// from group OLD to group NEW. A mapping with mode="delete" removes the
// product from a group, so the group must not show up in CatalogGroupIDs.
func TestReadRemovedCatalogGroups(t *testing.T) {
	docs := map[bmecat.Version]string{
		bmecat.Version12: `<BMECAT version="1.2"><T_UPDATE_PRODUCTS prev_version="1">
			<ARTICLE mode="update"><SUPPLIER_AID>A</SUPPLIER_AID></ARTICLE>
			<ARTICLE_TO_CATALOGGROUP_MAP mode="delete"><ART_ID>A</ART_ID><CATALOG_GROUP_ID>OLD</CATALOG_GROUP_ID></ARTICLE_TO_CATALOGGROUP_MAP>
			<ARTICLE_TO_CATALOGGROUP_MAP mode="new"><ART_ID>A</ART_ID><CATALOG_GROUP_ID>NEW</CATALOG_GROUP_ID></ARTICLE_TO_CATALOGGROUP_MAP>
			</T_UPDATE_PRODUCTS></BMECAT>`,
		bmecat.Version2005: `<BMECAT version="2005"><T_UPDATE_PRODUCTS prev_version="1">
			<PRODUCT mode="update"><SUPPLIER_PID>A</SUPPLIER_PID></PRODUCT>
			<PRODUCT_TO_CATALOGGROUP_MAP mode="delete"><PROD_ID>A</PROD_ID><CATALOG_GROUP_ID>OLD</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>
			<PRODUCT_TO_CATALOGGROUP_MAP mode="new"><PROD_ID>A</PROD_ID><CATALOG_GROUP_ID>NEW</CATALOG_GROUP_ID></PRODUCT_TO_CATALOGGROUP_MAP>
			</T_UPDATE_PRODUCTS></BMECAT>`,
	}
	for version, doc := range docs {
		t.Run(version.String(), func(t *testing.T) {
			c := read(t, doc)
			if len(c.products) != 1 {
				t.Fatalf("got %d products, want 1", len(c.products))
			}
			if got, want := c.products[0].CatalogGroupIDs, []string{"NEW"}; !slices.Equal(got, want) {
				t.Errorf("CatalogGroupIDs = %q, want %q", got, want)
			}
			if got, want := c.products[0].RemovedCatalogGroupIDs, []string{"OLD"}; !slices.Equal(got, want) {
				t.Errorf("RemovedCatalogGroupIDs = %q, want %q", got, want)
			}
		})
	}
}

// TestClassificationGroupSynonymsRoundTrip decodes and encodes a group with
// two synonyms. The DTDs of both versions allow one
// CLASSIFICATION_GROUP_SYNONYMS element that holds every SYNONYM.
func TestClassificationGroupSynonymsRoundTrip(t *testing.T) {
	const doc = `<CLASSIFICATION_GROUP type="leaf"><CLASSIFICATION_GROUP_ID>1</CLASSIFICATION_GROUP_ID>` +
		`<CLASSIFICATION_GROUP_NAME>Drill</CLASSIFICATION_GROUP_NAME>` +
		`<CLASSIFICATION_GROUP_SYNONYMS><SYNONYM>Borer</SYNONYM><SYNONYM>Driller</SYNONYM></CLASSIFICATION_GROUP_SYNONYMS>` +
		`</CLASSIFICATION_GROUP>`
	for version, group := range map[bmecat.Version]any{
		bmecat.Version12:   &bmecat12.ClassificationGroup{},
		bmecat.Version2005: &bmecat2005.ClassificationGroup{},
	} {
		t.Run(version.String(), func(t *testing.T) {
			if err := xml.NewDecoder(strings.NewReader(doc)).Decode(group); err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := xml.NewEncoder(&buf).Encode(group); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != doc {
				t.Errorf("round trip changed the group\n got: %s\nwant: %s", got, doc)
			}
		})
	}
}
