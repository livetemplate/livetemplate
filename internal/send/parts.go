package send

import (
	"sync"
	"unicode/utf8"
)

// maxPart is the largest text that goes to a browser at once, in bytes. A browser tells
// the page nothing about a message before all of it is there, so without parts a slow
// network looks like a dead connection.
const maxPart = 16 << 10

var partBuffers = sync.Pool{New: func() any { return new([maxPart]byte) }}

// Parts gives a message to write, in parts if it has more than 16 KB. A part starts with
// "+" if more parts follow, and with "=" if it is the last. The rest of it is text of the
// message. A message in one piece starts with "{", so the client knows which one it has.
//
// write must not keep text after it returns, because the next part, also of a different
// message, uses the same memory.
func Parts(message []byte, write func(text []byte) error) error {
	if len(message) <= maxPart {
		return write(message)
	}
	part := partBuffers.Get().(*[maxPart]byte)
	defer partBuffers.Put(part)
	for {
		n := cut(message, maxPart-1)
		part[0] = '+'
		if n == len(message) {
			part[0] = '='
		}
		copy(part[1:], message[:n])
		if err := write(part[:n+1]); err != nil || n == len(message) {
			return err
		}
		message = message[n:]
	}
}

// cut is the end of the longest start of text with at most size bytes and only whole
// characters, because a browser refuses half a character.
func cut(text []byte, size int) int {
	if len(text) <= size {
		return len(text)
	}
	for end := size; end > size-utf8.UTFMax; end-- {
		if utf8.RuneStart(text[end]) {
			return end
		}
	}
	return size // the text is no UTF-8
}
