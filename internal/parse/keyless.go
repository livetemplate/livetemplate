package parse

import (
	"slices"

	"github.com/livetemplate/livetemplate/internal/keys"
)

// Keyless is a {{range}} whose rows have no key, but an attribute that looks
// like one. Each such row has a hash of its values as its key.
type Keyless struct {
	Place     Place
	Attribute string
}

// keyless finds the lists like that. A list is there once, also if the page calls
// its template again.
func (m *marker) keyless() (found []Keyless) {
	for _, l := range m.lists {
		attribute, keyed := findKey(l.row, 0)
		if keyed || attribute == "" {
			continue
		}
		k := Keyless{Place{Line: l.at.Line}, attribute}
		if f := m.files[l.at]; f != nil {
			k.Place.File = f.shown()
		}
		if !slices.Contains(found, k) {
			found = append(found, k)
		}
	}
	return found
}

// findKey says if a row has a key, or else which attribute looks like one. It
// looks where buildList looks: on the first tag of the row, and if there is no
// key, in the one block of the row, as in wrappedItemKey.
func findKey(row *shape, depth int) (attribute string, keyed bool) {
	if _, _, ok := keys.FindKeyAttr(row.statics); ok {
		return "", true
	}
	attribute = keys.NoKeyAttr(row.statics)
	if len(row.nodes) != 1 || len(row.nodes[0].bodies) == 0 || depth == maxWrapperDescent {
		return attribute, false
	}
	keyed = true
	for _, body := range row.nodes[0].bodies {
		inside, ok := findKey(body, depth+1)
		keyed = keyed && ok
		if attribute == "" {
			attribute = inside
		}
	}
	return attribute, keyed
}
