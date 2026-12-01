//go:build !installer

package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

var latinFold = map[rune]rune{}

func init() {
	pairs := "àaáaâaãaäaåaāaăaąaçcćcčcďdđdèeéeêeëeēeėeęeěeğgìiíiîiïiīiįiıiłlñnńnňnòoóoôoõoöoøoōoőoŕrřrśsšsşsșsťtțtùuúuûuüuūuůuűuųuýyÿyźzżzžz"
	rs := []rune(pairs)
	for i := 0; i+1 < len(rs); i += 2 {
		latinFold[rs[i]] = rs[i+1]
		latinFold[unicode.ToUpper(rs[i])] = unicode.ToUpper(rs[i+1])
	}
}

func isMark(r rune) bool {
	return (r >= 0x064B && r <= 0x065F) || r == 0x0670 || r == 0x0640 ||
		(r >= 0x06D6 && r <= 0x06ED) || (r >= 0x0300 && r <= 0x036F)
}

// mapRune returns the folded rune, or -1 to drop it.
func mapRune(r rune, stripDiac, norm bool) rune {
	if stripDiac {
		if isMark(r) {
			return -1
		}
		if m, ok := latinFold[r]; ok {
			r = m
		}
	}
	if norm {
		switch r {
		case 'أ', 'إ', 'آ', 'ٱ':
			return 'ا'
		case 'ة':
			return 'ه'
		case 'ى', 'ئ':
			return 'ي'
		case 'ؤ':
			return 'و'
		}
	}
	return r
}

// foldStr normalises text for comparison. Returns s itself when nothing changes.
func foldStr(s string, lower, stripDiac, norm bool) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if lower {
		s = strings.ToLower(s)
	}
	if ascii || (!stripDiac && !norm) {
		return s
	}
	changed := false
	for _, r := range s {
		if mapRune(r, stripDiac, norm) != r {
			changed = true
			break
		}
	}
	if !changed {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if m := mapRune(r, stripDiac, norm); m >= 0 {
			b.WriteRune(m)
		}
	}
	return b.String()
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || isMark(r) }

// containsWord reports whether needle occurs in hay as a whole word.
func containsWord(hay, needle string) bool {
	if needle == "" {
		return true
	}
	off := 0
	for {
		k := strings.Index(hay[off:], needle)
		if k < 0 {
			return false
		}
		a := off + k
		b := a + len(needle)
		okA, okB := true, true
		if a > 0 {
			r, _ := utf8.DecodeLastRuneInString(hay[:a])
			okA = !isWordRune(r)
		}
		if b < len(hay) {
			r, _ := utf8.DecodeRuneInString(hay[b:])
			okB = !isWordRune(r)
		}
		if okA && okB {
			return true
		}
		_, sz := utf8.DecodeRuneInString(hay[a:])
		off = a + sz
	}
}

func wildMatch(p, s string) bool {
	pi, si := 0, 0
	star, match := -1, 0
	for si < len(s) {
		if pi < len(p) && p[pi] == '?' {
			_, sz := utf8.DecodeRuneInString(s[si:])
			si += sz
			pi++
		} else if pi < len(p) && p[pi] == '*' {
			star = pi
			match = si
			pi++
		} else if pi < len(p) && p[pi] == s[si] {
			pi++
			si++
		} else if star >= 0 {
			pi = star + 1
			_, sz := utf8.DecodeRuneInString(s[match:])
			match += sz
			si = match
		} else {
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

func extOf(lower string) string {
	if i := strings.LastIndexByte(lower, '.'); i >= 0 {
		return lower[i+1:]
	}
	return ""
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '\n' || r == '\r' || r == ',' }) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
