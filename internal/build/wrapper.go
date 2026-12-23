package build

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"

	"golang.org/x/net/html"
)

// GenerateRandomID generates a random ID for the wrapper div.
// Panics if crypto/rand fails (extremely rare, indicates serious system issue).
func GenerateRandomID() string {
	const randomIDBytes = 8
	b := make([]byte, randomIDBytes)
	if _, err := cryptorand.Read(b); err != nil {
		// crypto/rand failure is catastrophic - system entropy source is broken
		panic(fmt.Sprintf("crypto/rand.Read failed: %v", err))
	}
	return "lvt-" + hex.EncodeToString(b)
}

// FindBodyNode recursively finds the body element in an HTML document tree.
func FindBodyNode(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "body" {
		return n
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := FindBodyNode(child); found != nil {
			return found
		}
	}
	return nil
}
