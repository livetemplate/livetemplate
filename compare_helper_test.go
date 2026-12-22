package livetemplate

import "github.com/livetemplate/livetemplate/internal/diff"

// compareTreesAndGetChanges compares two trees and returns only changed dynamics
func (t *Template) compareTreesAndGetChanges(oldTree, newTree *treeNode) *treeNode {
	return diff.Compare(oldTree, newTree, nil)
}
