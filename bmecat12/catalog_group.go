package bmecat12

import "encoding/xml"

// CatalogGroupSystem is the navigation tree of a new catalog. The group
// system description follows the CATALOG_STRUCTURE entries in both versions.
type CatalogGroupSystem struct {
	XMLName xml.Name `xml:"CATALOG_GROUP_SYSTEM"`

	ID          string          `xml:"GROUP_SYSTEM_ID,omitempty"`
	Name        string          `xml:"GROUP_SYSTEM_NAME,omitempty"`
	Groups      []*CatalogGroup `xml:"CATALOG_STRUCTURE"`
	Description string          `xml:"GROUP_SYSTEM_DESCRIPTION,omitempty"`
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

	Type        string `xml:"type,attr,omitempty"`
	ID          string `xml:"GROUP_ID"`
	Name        string `xml:"GROUP_NAME"`
	Description string `xml:"GROUP_DESCRIPTION,omitempty"`
	// ParentID is nil or "0" for a root group. PARENT_ID is mandatory, so a nil
	// ParentID is written as "0".
	ParentID *string                `xml:"PARENT_ID"`
	Order    int                    `xml:"GROUP_ORDER,omitempty"`
	MimeInfo *MimeInfo              `xml:"MIME_INFO,omitempty"`
	UDX      *UserDefinedExtensions `xml:"USER_DEFINED_EXTENSIONS,omitempty"`
	Keywords []string               `xml:"KEYWORD,omitempty"`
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

type ArticleToCatalogGroupMap struct {
	XMLName xml.Name `xml:"ARTICLE_TO_CATALOGGROUP_MAP"`

	// Mode is "new" or "delete" in an article update, where the Writer defaults it
	// to "new". A new catalog only adds mappings: the Writer omits the mode
	// there and rejects "delete".
	Mode string `xml:"mode,attr,omitempty"`

	ArticleID      string `xml:"ART_ID"`
	CatalogGroupID string `xml:"CATALOG_GROUP_ID"`
	// Order is the position of the article within the group.
	Order int `xml:"ARTICLE_TO_CATALOGGROUP_MAP_ORDER,omitempty"`
}
