package diff

// holdsHTML reports static HTML in the changes of a row. The operations of an
// inner list are not looked at: they bring only the HTML that they may bring,
// because an inner list that must go in full is no list of operations.
func holdsHTML(changes *TreeNode) bool {
	if len(changes.Statics) > 0 {
		return true
	}
	for _, v := range changes.Dynamics {
		if part, ok := v.(*TreeNode); ok && holdsHTML(part) {
			return true
		}
	}
	return false
}
