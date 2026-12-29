package bmecat2005

import (
	"encoding/xml"
	"fmt"

	"github.com/olivere/bmecat/internal"
)

// systemCollector collects what a CATALOG_GROUP_SYSTEM and a
// CLASSIFICATION_SYSTEM say about themselves, without their groups. The first
// pass fills it, because GROUP_SYSTEM_DESCRIPTION follows the groups. The
// second pass finds a system by the byte offset of its start tag.
type systemCollector struct {
	dec     *internal.Decoder
	max     int64 // most input bytes to collect; < 0 means no limit
	used    int64
	catalog map[int64]*CatalogGroupSystem // nil when nobody wants them
	classif map[int64]*ClassificationSystem

	// The system the decoder is in, if any, and the depth of its children.
	catalogSystem *CatalogGroupSystem
	classifSystem *ClassificationSystem
	depth         int
}

// start looks at a start tag that began at the given offset. It decodes the
// element when it belongs to the description of a system.
func (c *systemCollector) start(se *xml.StartElement, offset int64) error {
	if c.catalogSystem == nil && c.classifSystem == nil {
		at := c.dec.InputOffset()
		switch {
		case se.Name.Local == "CATALOG_GROUP_SYSTEM" && c.catalog != nil:
			c.catalogSystem = &CatalogGroupSystem{XMLName: se.Name}
			c.catalog[at] = c.catalogSystem
		case se.Name.Local == "CLASSIFICATION_SYSTEM" && c.classif != nil:
			c.classifSystem = &ClassificationSystem{XMLName: se.Name}
			c.classif[at] = c.classifSystem
		default:
			return nil
		}
		c.depth = c.dec.Depth() + 1
		return c.count(se, offset)
	}
	if c.dec.Depth() != c.depth {
		return nil
	}
	var field any
	if cs := c.catalogSystem; cs != nil {
		switch se.Name.Local {
		case "GROUP_SYSTEM_ID":
			field = &cs.ID
		case "GROUP_SYSTEM_NAME":
			field = &cs.Name
		case "GROUP_SYSTEM_DESCRIPTION":
			field = &cs.Description
		}
	} else {
		cs := c.classifSystem
		switch se.Name.Local {
		case "CLASSIFICATION_SYSTEM_NAME":
			field = &cs.Name
		case "CLASSIFICATION_SYSTEM_FULLNAME":
			field = &cs.FullName
		case "CLASSIFICATION_SYSTEM_VERSION":
			field = &cs.Version
		case "CLASSIFICATION_SYSTEM_DESCR":
			field = &cs.Description
		case "CLASSIFICATION_SYSTEM_LEVELS":
			field = &cs.Levels
		case "CLASSIFICATION_SYSTEM_LEVEL_NAMES":
			field = &cs.LevelNames
		}
	}
	if field == nil {
		return nil
	}
	if err := c.dec.DecodeElement(field, se); err != nil {
		return fmt.Errorf("bmecat/reader: unable to decode %s around byte offset %d: %w", se.Name.Local, c.dec.InputOffset(), err)
	}
	return c.count(se, offset)
}

// end looks at an end tag Token returned.
func (c *systemCollector) end() {
	if c.dec.Depth() < c.depth-1 {
		c.catalogSystem, c.classifSystem, c.depth = nil, nil, 0
	}
}

// count adds the input since offset to what the collector holds.
func (c *systemCollector) count(se *xml.StartElement, offset int64) error {
	c.used += c.dec.InputOffset() - offset
	if c.max >= 0 && c.used > c.max {
		return fmt.Errorf("bmecat/reader: unable to record %s around byte offset %d: %w: the descriptions of the group systems take more than %d bytes", se.Name.Local, c.dec.InputOffset(), ErrLimitExceeded, c.max)
	}
	return nil
}
