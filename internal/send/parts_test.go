package send

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// testdata/parts.json has messages in parts. The client joins them (tests/parts.test.ts
// in the client repo).
//
//	go test -run TestParts ./internal/send           compares the parts with the file
//	go test -run TestParts ./internal/send -update   writes the file

var updateParts = flag.Bool("update", false, "write testdata/parts.json")

const partsFile = "../../testdata/parts.json"

// The message is {"tree":{"0":"<text, times times>"}}.
type partsCase struct {
	Text  string   `json:"text"`
	Times int      `json:"times"`
	Parts []string `json:"parts"`
}

func partsOf(t *testing.T, message string) (parts []string) {
	t.Helper()
	err := Parts([]byte(message), func(text []byte) error {
		parts = append(parts, string(text))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

func TestParts(t *testing.T) {
	cases := []partsCase{{Text: "a", Times: 1}, {Text: "aü€😀", Times: 4000}}
	for i, c := range cases {
		cases[i].Parts = partsOf(t, `{"tree":{"0":"`+strings.Repeat(c.Text, c.Times)+`"}}`)
	}
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cases); err != nil {
		t.Fatal(err)
	}
	if *updateParts {
		if err := os.WriteFile(partsFile, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want, err := os.ReadFile(partsFile); err != nil || !bytes.Equal(got.Bytes(), want) {
		t.Errorf("the parts differ from %s (%v). If this is wanted, run go test -run TestParts ./internal/send -update", partsFile, err)
	}
}

func TestPartsRandom(t *testing.T) {
	chars := []string{"a", "ü", "€", "😀"}
	for seed := range uint64(300) {
		random := rand.New(rand.NewPCG(seed, 0))
		size := random.IntN(4)*maxPart + random.IntN(9) - 4
		message := []byte("{")
		for len(message) < size {
			message = append(message, chars[random.IntN(len(chars))]...)
		}
		parts := partsOf(t, string(message))
		if len(message) <= maxPart {
			if !slices.Equal(parts, []string{string(message)}) {
				t.Fatalf("seed %d: a message of %d bytes has %d parts", seed, len(message), len(parts))
			}
			continue
		}
		joined := ""
		for i, part := range parts {
			mark := byte('+')
			if i == len(parts)-1 {
				mark = '='
			} else if len(part) <= maxPart-utf8.UTFMax {
				t.Fatalf("seed %d: part %d has only %d bytes", seed, i, len(part))
			}
			if part[0] != mark || len(part) > maxPart || !utf8.ValidString(part) {
				t.Fatalf("seed %d: part %d of %d is wrong: mark %q, %d bytes, valid %t", seed, i, len(parts), part[0], len(part), utf8.ValidString(part))
			}
			joined += part[1:]
		}
		if joined != string(message) {
			t.Fatalf("seed %d: the parts are not the message", seed)
		}
	}
}

func TestPartsOfBrokenText(t *testing.T) {
	message := strings.Repeat("\x80", 3*maxPart)
	joined := ""
	for _, part := range partsOf(t, message) {
		joined += part[1:]
	}
	if joined != message {
		t.Error("the parts are not the message")
	}
}

func TestPartsStopAtAnError(t *testing.T) {
	gone, writes := errors.New("gone"), 0
	err := Parts(make([]byte, 3*maxPart), func([]byte) error { writes++; return gone })
	if err != gone || writes != 1 {
		t.Errorf("%d writes and the error %v", writes, err)
	}
}

func TestPartsAllocs(t *testing.T) {
	message := make([]byte, maxPart)
	write := func([]byte) error { return nil }
	if n := testing.AllocsPerRun(100, func() { _ = Parts(message, write) }); n != 0 {
		t.Errorf("a message in one piece costs %v allocations", n)
	}
}

func BenchmarkParts(b *testing.B) {
	write := func([]byte) error { return nil }
	for name, size := range map[string]int{"1KB": 1 << 10, "100KB": 100 << 10} {
		message := bytes.Repeat([]byte("x"), size)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = Parts(message, write)
			}
		})
	}
}
