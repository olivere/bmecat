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

	Type        string  `xml:"type,attr,omitempty"`
	ID          string  `xml:"GROUP_ID"`
	Name        string  `xml:"GROUP_NAME"`
	Description string  `xml:"GROUP_DESCRIPTION,omitempty"`
	ParentID    *string `xml:"PARENT_ID,omitempty"`
	Order       int     `xml:"GROUP_ORDER,omitempty"`
	// MIME_INFO
	// USER_DEFINED_EXTENSIONS
	Keywords []string `xml:"KEYWORD,omitempty"`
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

	// Mode must be "new" or "delete" for product updates. Omit it for a new catalog.
	Mode string `xml:"mode,attr,omitempty"`

	ArticleID      string `xml:"ART_ID"`
	CatalogGroupID string `xml:"CATALOG_GROUP_ID"`
}
