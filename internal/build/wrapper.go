package build

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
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
