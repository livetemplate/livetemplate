package build

// Size is about the memory of a tree in bytes, without the static HTML, which all trees of a
// template share.
func (tn *TreeNode) Size() int {
	if tn == nil {
		return 0
	}
	n := 112 + sizeOfAll(tn.Dynamics) + sizeOfText(tn.AutoKey)
	if tn.Metadata != nil {
		n += 16
	}
	if list := tn.Range; list != nil {
		n += 128 + sizeOfAll(list.Items) + sizeOfTexts(list.Keys)
		if small := list.StreamState; small != nil {
			n += 64 + sizeOfTexts(small.Keys) + 8*cap(small.Hashes) + small.Exemplar.Size()
		}
	}
	return n
}

func sizeOfAll(values []any) int {
	n := 16 * cap(values)
	for _, value := range values {
		switch v := value.(type) {
		case string:
			n += 16 + sizeOfText(v)
		case TextSum:
			n += 24
		case *TreeNode:
			n += v.Size()
		}
	}
	return n
}

func sizeOfTexts(texts []string) int {
	n := 16 * cap(texts)
	for _, text := range texts {
		n += sizeOfText(text)
	}
	return n
}

// sizeOfText rounds up, because the memory for a small text comes in steps.
func sizeOfText(text string) int { return (len(text) + 15) &^ 15 }
