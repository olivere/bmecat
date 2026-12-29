package bmecat2005

import (
	"encoding/xml"
	"strconv"
	"strings"
)

// CatalogGroupSystem is the navigation tree of a new catalog. The group
// system description follows the CATALOG_STRUCTURE entries in both versions.
type CatalogGroupSystem struct {
	XMLName xml.Name `xml:"CATALOG_GROUP_SYSTEM"`

	ID          string           `xml:"GROUP_SYSTEM_ID,omitempty"`
	Name        LocalizedStrings `xml:"GROUP_SYSTEM_NAME,omitempty"`
	Groups      []*CatalogGroup  `xml:"CATALOG_STRUCTURE"`
	Description LocalizedStrings `xml:"GROUP_SYSTEM_DESCRIPTION,omitempty"`
}

// IsBlank reports whether the system has no groups to write.
func (cs *CatalogGroupSystem) IsBlank() bool {
	if cs != nil {
		for _, group := range cs.Groups {
			if group != nil {
				return false
			}
		}
	}
	return true
}

type CatalogGroup struct {
	XMLName xml.Name `xml:"CATALOG_STRUCTURE"`

	Type        string           `xml:"type,attr,omitempty"`
	ID          string           `xml:"GROUP_ID"`
	Name        LocalizedStrings `xml:"GROUP_NAME"`
	Description LocalizedStrings `xml:"GROUP_DESCRIPTION,omitempty"`
	// ParentID is nil or "0" for a root group. PARENT_ID is mandatory, so a nil
	// ParentID is written as "0".
	ParentID *string                `xml:"PARENT_ID"`
	Order    int                    `xml:"GROUP_ORDER,omitempty"`
	MimeInfo *MimeInfo              `xml:"MIME_INFO,omitempty"`
	UDX      *UserDefinedExtensions `xml:"USER_DEFINED_EXTENSIONS,omitempty"`
	Keywords LocalizedStrings       `xml:"KEYWORD,omitempty"`
}

// MarshalXML writes the group with PARENT_ID 0 when it has no parent.
func (cg *CatalogGroup) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	type plain CatalogGroup // drops this method
	out := plain(*cg)
	if out.ParentID == nil {
		out.ParentID = new("0")
	}
	start.Name.Local = "CATALOG_STRUCTURE"
	return e.EncodeElement(out, start)
}

func (cg *CatalogGroup) IsRoot() bool {
	return cg.Type == "root"
}

func (cg *CatalogGroup) IsNode() bool {
	return cg.Type == "node"
}

func (cg *CatalogGroup) IsLeaf() bool {
	return cg.Type == "leaf"
}

// ProductToCatalogGroupMap is the BMEcat 2005 equivalent of the 1.2
// ARTICLE_TO_CATALOGGROUP_MAP: it links a product (PROD_ID) to a catalog
// group (CATALOG_GROUP_ID).
type ProductToCatalogGroupMap struct {
	XMLName xml.Name `xml:"PRODUCT_TO_CATALOGGROUP_MAP"`

	// Mode is "new" or "delete" in a product update, where the Writer defaults it
	// to "new". A new catalog only adds mappings: the Writer omits the mode
	// there and rejects "delete".
	Mode string `xml:"mode,attr,omitempty"`

	ProductID string `xml:"PROD_ID"`
	// SupplierIDRef refers to the supplier of the product.
	SupplierIDRef  *IDRef `xml:"SUPPLIER_IDREF,omitempty"`
	CatalogGroupID string `xml:"CATALOG_GROUP_ID"`
	// Order is the position of the product within the group.
	// When reading, a value that is not an integer counts as unset.
	Order int `xml:"PRODUCT_TO_CATALOGGROUP_MAP_ORDER,omitempty"`
}

// UnmarshalXML reads the mapping. The order is only a hint for sorting, so a
// malformed one leaves Order at 0 instead of failing the whole document.
func (m *ProductToCatalogGroupMap) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	type Plain ProductToCatalogGroupMap // drops this method; exported for XMLName
	var in struct {
		Plain
		Order string `xml:"PRODUCT_TO_CATALOGGROUP_MAP_ORDER"` // hides Plain.Order
	}
	if err := d.DecodeElement(&in, &start); err != nil {
		return err
	}
	*m = ProductToCatalogGroupMap(in.Plain)
	if order, err := strconv.Atoi(strings.TrimSpace(in.Order)); err == nil {
		m.Order = order
	}
	return nil
}
