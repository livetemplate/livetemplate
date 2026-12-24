package diff

// holdsHTML reports static HTML in the changes of a row. The operations of an
// inner list are not looked at: they bring only the HTML that they may bring,
// because an inner list that must go in full is no list of operations.
func holdsHTML(changes interface{}) bool {
	m, ok := changes.(map[string]interface{})
	if !ok {
		return false
	}
	for k, v := range m {
		if k == "s" || holdsHTML(v) {
			return true
		}
	}
	return false
}
