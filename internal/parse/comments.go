package parse

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// maskUnit is a letter that nobody types, and that HTML reads as text.
const maskUnit = "\ue000"

// stripComments removes the HTML comments of a template file, so that a
// {{define}} in a comment is no template and an action in it is no slot. A
// template comment with the same line breaks takes the place of each. So the
// lines keep their numbers, and {{- removes the space only up to the comment.
//
// It reads each {{...}} as one word, so "<!--" in an action is no comment. The
// tokenizer knows HTML, so "<!--" in an attribute, a <script>, a <style> or a
// <textarea> is no comment.
func stripComments(src Source) (string, error) {
	if !strings.Contains(src.Text, "<!--") {
		return src.Text, nil
	}
	// The space ends the name of a tag: <script{{if .A}} async{{end}}>.
	masked, _, restore := maskActions(src.Text, " ")

	var b strings.Builder
	b.Grow(len(masked))
	lost := lostBlocks{}
	z := html.NewTokenizer(strings.NewReader(masked))
	for {
		kind := z.Next()
		raw := string(z.Raw())
		if kind != html.CommentToken || !strings.HasPrefix(raw, "<!--") {
			lost.page(restore.Replace(raw))
			b.WriteString(raw)
			if kind == html.ErrorToken { // the end, and what is left of an open tag
				return restore.Replace(b.String()), nil
			}
			continue
		}
		comment := restore.Replace(raw)
		if word, at := lost.comment(comment); word != "" {
			line := 1 + strings.Count(restore.Replace(b.String())+comment[:at], "\n")
			return "", &Error{File: src.Name, Line: line, Msg: "{{" + word + "}} is in an HTML comment, and its block is not: a comment removes the actions in it, so write the action outside the comment"}
		}
		b.WriteString("{{/*" + strings.Repeat("\n", strings.Count(comment, "\n")) + "*/}}")
	}
}

// lostBlocks finds a block that loses its condition with the comments, and the
// page around it stays correct for Go: a block that starts in one comment and
// ends in another, or an {{else}} that is alone in a comment. All other parts of
// a block in a comment give an error of Go, or are only words about a template.
type lostBlocks struct {
	inPage     int   // the blocks of the page that are open
	inComments []int // the comment of each block that a comment opened
	comments   int
}

var actionWord = regexp.MustCompile(`^\{\{(?:-\s)?\s*(\w+)(\s+\S)?`)

// eachWord calls fn with the first word of each action, and says if a value
// follows it.
func eachWord(text string, fn func(word string, value bool, at int)) {
	for at := 0; ; {
		start := strings.Index(text[at:], "{{")
		if start < 0 {
			return
		}
		start += at
		if at = actionEnd(text, start); at < 0 {
			return
		}
		if m := actionWord.FindStringSubmatch(strings.TrimSuffix(text[start:at], "}}")); m != nil {
			fn(m[1], m[2] != "" && strings.TrimSpace(m[2]) != "-", start)
		}
	}
}

func opensBlock(word string) bool {
	return slices.Contains([]string{"if", "with", "range", "define", "block"}, word)
}

func (l *lostBlocks) page(text string) {
	eachWord(text, func(word string, _ bool, _ int) {
		if opensBlock(word) {
			l.inPage++
		} else if word == "end" {
			l.inPage--
		}
	})
}

// comment returns the action that a comment takes from a block, and its position.
func (l *lostBlocks) comment(text string) (lost string, at int) {
	l.comments++
	eachWord(text, func(word string, value bool, pos int) {
		last := len(l.inComments) - 1
		switch {
		case lost != "":
		case opensBlock(word):
			if value { // {{range}} alone is a word about a template
				l.inComments = append(l.inComments, l.comments)
			}
		case word != "else" && word != "end":
		case last >= 0 && l.inComments[last] != l.comments, last < 0 && word == "else" && l.inPage > 0:
			lost, at = word, pos
		case last >= 0 && word == "end":
			l.inComments = l.inComments[:last]
		}
	})
	return lost, at
}

// maskActions writes a placeholder in place of each {{...}}: mask, a number and
// mask. mask starts with prefix and is not in s. The replacer puts the actions
// back.
func maskActions(s, prefix string) (masked, mask string, restore *strings.Replacer) {
	mask = prefix + maskUnit
	for strings.Contains(s, mask) {
		mask += maskUnit
	}
	var b strings.Builder
	b.Grow(len(s))
	var actions []string // each placeholder, and then its action
	i := 0
	for i < len(s) {
		start := strings.Index(s[i:], "{{")
		if start < 0 {
			b.WriteString(s[i:])
			break
		}
		start += i
		b.WriteString(s[i:start])

		end := actionEnd(s, start)
		if end < 0 {
			// The parser of the template reports the action with no end.
			b.WriteString(s[start:])
			break
		}

		placeholder := mask + strconv.Itoa(len(actions)) + mask
		b.WriteString(placeholder)
		actions = append(actions, placeholder, s[start:end])
		i = end
	}
	return b.String(), mask, strings.NewReplacer(actions...)
}

// actionEnd returns the index just past the `}}` that closes the action
// beginning at start (where s[start:] begins with "{{"), or -1 if unterminated.
// It skips over string, raw-string, char literals, and `/* */` comments so a
// `}}` inside any of them does not end the action prematurely.
func actionEnd(s string, start int) int {
	for i := start + 2; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "}}"):
			return i + 2
		case s[i] == '"':
			i = skipQuoted(s, i, '"')
		case s[i] == '\'':
			i = skipQuoted(s, i, '\'')
		case s[i] == '`':
			i = skipRawString(s, i)
		case strings.HasPrefix(s[i:], "/*"):
			i = skipActionComment(s, i)
		default:
			i++
		}
		if i < 0 {
			return -1
		}
	}
	return -1
}

// skipQuoted returns the index just past the closing quote q (with backslash
// escapes), where s[i] == q opens the literal, or -1 if unterminated.
func skipQuoted(s string, i int, q byte) int {
	for i++; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++ // skip the escaped byte
			if i >= len(s) {
				return -1 // trailing backslash: unterminated
			}
		case q:
			return i + 1
		}
	}
	return -1
}

// skipRawString returns the index just past the closing backtick (raw strings
// have no escapes), where s[i] == '`', or -1 if unterminated.
func skipRawString(s string, i int) int {
	for i++; i < len(s); i++ {
		if s[i] == '`' {
			return i + 1
		}
	}
	return -1
}

// skipActionComment returns the index just past the `*/` closing the action
// comment opened by `/*` at i, or -1 if unterminated.
func skipActionComment(s string, i int) int {
	if end := strings.Index(s[i+2:], "*/"); end >= 0 {
		return i + 2 + end + 2
	}
	return -1
}
