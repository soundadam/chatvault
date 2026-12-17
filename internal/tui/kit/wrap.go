package kit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// Wrap breaks plain text into lines of at most w cells, for copy in either
// English or Chinese. ansi.Wrap keeps English words whole but leaves a run
// of Chinese with no spaces to a hard break wherever the cells run out, so
// lines can start with "，" or "）" and end with "（". Wrap treats every CJK
// character as its own breakable unit, keeps ASCII words whole (hard-breaking
// only a word wider than w), and follows the usual line-breaking rules for
// CJK punctuation: closing marks never start a line and opening marks never
// end one. Spaces at a break are dropped. w below 1 counts as 1.
func Wrap(text string, w int) []string {
	w = max(1, w)
	if text == "" {
		return []string{""}
	}
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		lines = append(lines, wrapPara(para, w)...)
	}
	return lines
}

// wrapUnit is a run that must stay on one line, and whether a space came
// before it.
type wrapUnit struct {
	text  string
	space bool
}

func wrapPara(s string, w int) []string {
	units := wrapUnits(s)
	if len(units) == 0 {
		return []string{""}
	}
	var lines []string
	var cur strings.Builder
	curW := 0
	flush := func() {
		lines = append(lines, cur.String())
		cur.Reset()
		curW = 0
	}
	for _, u := range units {
		uw := ansi.StringWidth(u.text)
		sp := 0
		if u.space && curW > 0 {
			sp = 1
		}
		if curW+sp+uw <= w {
			if sp == 1 {
				cur.WriteByte(' ')
			}
			cur.WriteString(u.text)
			curW += sp + uw
			continue
		}
		if curW > 0 {
			flush()
		}
		// A unit wider than a whole line: break it by cells.
		for ansi.StringWidth(u.text) > w {
			head := cutCells(u.text, w)
			// Leave no closing mark to start the next line.
			for len([]rune(head)) > 1 && startsNoLineStart(u.text[len(head):]) {
				_, n := utf8.DecodeLastRuneInString(head)
				head = head[:len(head)-n]
			}
			lines = append(lines, head)
			u.text = u.text[len(head):]
		}
		cur.WriteString(u.text)
		curW = ansi.StringWidth(u.text)
	}
	if curW > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}

// cutCells is the longest prefix of s at most w cells wide, at least one
// rune so the caller always moves on.
func cutCells(s string, w int) string {
	n, cells := 0, 0
	for i, r := range s {
		rw := ansi.StringWidth(string(r))
		if cells+rw > w && i > 0 {
			return s[:i]
		}
		cells += rw
		n = i + len(string(r))
	}
	return s[:n]
}

// wrapUnits splits s into unbreakable runs: an ASCII (or other spaced
// script) word, or one CJK character with any closing marks after it and
// opening marks before it glued on.
func wrapUnits(s string) []wrapUnit {
	var units []wrapUnit
	var word strings.Builder
	space, glueNext := false, false
	add := func(t string) {
		if glueNext && len(units) > 0 {
			units[len(units)-1].text += t
			glueNext = false
			space = false
			return
		}
		units = append(units, wrapUnit{text: t, space: space})
		space = false
	}
	endWord := func() {
		if word.Len() > 0 {
			add(word.String())
			word.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == ' ' || r == '\t':
			endWord()
			if !glueNext {
				space = true
			}
		case noLineStart(r):
			// Closing marks stay with what comes before them, even an
			// ASCII word ("（v4.1）").
			if word.Len() > 0 {
				word.WriteRune(r)
				continue
			}
			if len(units) > 0 && !space {
				units[len(units)-1].text += string(r)
				continue
			}
			add(string(r))
		case noLineEnd(r):
			endWord()
			add(string(r))
			glueNext = true
		case isCJK(r):
			endWord()
			add(string(r))
		default:
			if glueNext && word.Len() == 0 && len(units) > 0 {
				// An opening mark glues on to the word after it.
				word.WriteString(units[len(units)-1].text)
				space = units[len(units)-1].space
				units = units[:len(units)-1]
				glueNext = false
			}
			word.WriteRune(r)
		}
	}
	endWord()
	return units
}

// startsNoLineStart reports whether s begins with a closing mark.
func startsNoLineStart(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return s != "" && noLineStart(r)
}

// noLineStart reports a CJK closing mark that must not begin a line.
func noLineStart(r rune) bool {
	return strings.ContainsRune("，。、；：？！）」』”’》〉】〕…—·～％", r)
}

// noLineEnd reports a CJK opening mark that must not end a line.
func noLineEnd(r rune) bool {
	return strings.ContainsRune("（「『“‘《〈【〔", r)
}

// isCJK reports a character that may break on either side: Han, kana,
// Hangul, and full-width forms.
func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r) || (r >= 0xFF01 && r <= 0xFF60) || (r >= 0x3000 && r <= 0x303F)
}
