package parse

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The escapers below give the same bytes as html/template's escapers for a
// plain string (html/template/html.go :: htmlReplacer and its tables), and
// return s itself when nothing needs escaping. FuzzFastEscaperParity compares
// each with the stdlib func it stands for.

// filterFailsafe is what html/template writes for a value it rejects.
const filterFailsafe = "ZgotmplZ"

var (
	htmlTable          = replacementTable("\uFFFD", `"&'+<>`)
	htmlKeepPlusTable  = replacementTable("\uFFFD", `"&'<>`)
	htmlNospaceTable   = replacementTable("&#xfffd;", "\t\n\v\f\r \"&'+<=>`")
	htmlEntityForASCII = map[byte]string{
		'\t': "&#9;", '\n': "&#10;", '\v': "&#11;", '\f': "&#12;", '\r': "&#13;",
		' ': "&#32;", '"': "&#34;", '&': "&amp;", '\'': "&#39;", '+': "&#43;",
		'<': "&lt;", '=': "&#61;", '>': "&gt;", '`': "&#96;",
	}
)

func replacementTable(nul, chars string) *[utf8.RuneSelf]string {
	var t [utf8.RuneSelf]string
	t[0] = nul
	for i := 0; i < len(chars); i++ {
		t[chars[i]] = htmlEntityForASCII[chars[i]]
	}
	return &t
}

// escapeHTML is htmlescaper and attrescaper for a plain string.
func escapeHTML(s string) string { return replaceASCII(s, htmlTable) }

// escapeHTMLKeepPlus is attrescaper for a plain string, with '+' kept.
func escapeHTMLKeepPlus(s string) string { return replaceASCII(s, htmlKeepPlusTable) }

// replaceASCII replaces the ASCII bytes that table names. Every other byte,
// also of invalid UTF-8, stays as it is, as html/template's badRunes mode does.
func replaceASCII(s string, table *[utf8.RuneSelf]string) string {
	i := 0
	for i < len(s) && (s[i] >= utf8.RuneSelf || table[s[i]] == "") {
		i++
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:i])
	for ; i < len(s); i++ {
		if c := s[i]; c < utf8.RuneSelf && table[c] != "" {
			b.WriteString(table[c])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// escapeNospace is nospaceescaper for a plain string. Besides the ASCII table
// it writes the runes U+FDD0 to U+FDEF and U+FFF0 to U+FFFF, and each byte of
// invalid UTF-8, as numeric references.
func escapeNospace(s string) string {
	if s == "" {
		return filterFailsafe
	}
	i := 0
	for i < len(s) {
		if c := s[i]; c < utf8.RuneSelf {
			if htmlNospaceTable[c] != "" {
				break
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if nospaceBadRune(r) {
			break
		}
		i += w
	}
	if i == len(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	b.WriteString(s[:i])
	for i < len(s) {
		c := s[i]
		if c < utf8.RuneSelf {
			if repl := htmlNospaceTable[c]; repl != "" {
				b.WriteString(repl)
			} else {
				b.WriteByte(c)
			}
			i++
			continue
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if nospaceBadRune(r) {
			b.WriteString("&#x")
			b.WriteString(strconv.FormatInt(int64(r), 16))
			b.WriteByte(';')
		} else {
			b.WriteString(s[i : i+w])
		}
		i += w
	}
	return b.String()
}

func nospaceBadRune(r rune) bool {
	return 0xfdd0 <= r && r <= 0xfdef || 0xfff0 <= r && r <= 0xffff
}
