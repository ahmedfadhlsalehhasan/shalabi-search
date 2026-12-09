//go:build windows && !installer

package main

// Everything-style search functions: dates, sizes, drives and folders.
//
//   dm:today  dc:thisweek  da:yesterday      date modified / created / accessed
//   dm:2026  dm:2026-12  dm:2026-12-09  dm:9/12/2026
//   dm:>2026-01-01  dm:<=2025  dm:2026-01-01..2026-03-31
//   dm:last3days  dm:past2weeks  dm:lastmonth
//   size:>10mb  size:<1kb  size:1mb..5mb  size:empty|tiny|small|medium|large|huge|gigantic
//   c:   d:|e:   parent:c:\users   path:word   startwith:abc   endwith:xyz

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	metaModified = iota
	metaCreated
	metaAccessed
	metaSize
)

// metaTerm is checked against the file's attributes after the name terms.
type metaTerm struct {
	field  int
	neg    bool
	lo, hi int64 // inclusive lo, exclusive hi; size uses inclusive hi
}

var dateFields = map[string]int{
	"dm": metaModified, "datemodified": metaModified, "تعديل": metaModified, "تاريخ": metaModified,
	"dc": metaCreated, "datecreated": metaCreated, "إنشاء": metaCreated, "انشاء": metaCreated,
	"da": metaAccessed, "dateaccessed": metaAccessed, "وصول": metaAccessed,
}

func fileTime(t time.Time) int64 { return t.UnixNano()/100 + 116444736000000000 }

func dayStart(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// weekStart: the week starts on Saturday, as in Yemen and most Arab countries.
func weekStart(t time.Time) time.Time {
	d := dayStart(t)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 1) % 7))
}

var arDigits = strings.NewReplacer("٠", "0", "١", "1", "٢", "2", "٣", "3", "٤", "4", "٥", "5", "٦", "6", "٧", "7", "٨", "8", "٩", "9")

// dateRange turns one date value into the interval [from, to).
func dateRange(v string, now time.Time) (time.Time, time.Time, bool) {
	v = strings.ToLower(arDigits.Replace(strings.TrimSpace(v)))
	today := dayStart(now)
	switch v {
	case "today", "اليوم":
		return today, today.AddDate(0, 0, 1), true
	case "yesterday", "أمس", "امس":
		return today.AddDate(0, 0, -1), today, true
	case "thisweek", "الأسبوع", "الاسبوع", "هذاالأسبوع", "هذاالاسبوع":
		w := weekStart(now)
		return w, w.AddDate(0, 0, 7), true
	case "lastweek", "الأسبوعالماضي", "الاسبوعالماضي":
		w := weekStart(now)
		return w.AddDate(0, 0, -7), w, true
	case "thismonth", "الشهر", "هذاالشهر":
		m := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		return m, m.AddDate(0, 1, 0), true
	case "lastmonth", "الشهرالماضي":
		m := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		return m.AddDate(0, -1, 0), m, true
	case "thisyear", "السنة", "هذهالسنة", "هذاالعام", "العام":
		y := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
		return y, y.AddDate(1, 0, 0), true
	case "lastyear", "السنةالماضية", "العامالماضي":
		y := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
		return y.AddDate(-1, 0, 0), y, true
	}
	// last3days, past2weeks, lastmonth-style rolling windows: lastN<unit> / pastN<unit>
	for _, pre := range []string{"last", "past"} {
		if !strings.HasPrefix(v, pre) {
			continue
		}
		rest := v[len(pre):]
		n := 1
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i > 0 {
			n, _ = strconv.Atoi(rest[:i])
		}
		end := now.Add(time.Second)
		switch strings.TrimSuffix(rest[i:], "s") {
		case "minute", "min":
			return now.Add(-time.Duration(n) * time.Minute), end, true
		case "hour":
			return now.Add(-time.Duration(n) * time.Hour), end, true
		case "day":
			return today.AddDate(0, 0, -(n - 1)), today.AddDate(0, 0, 1), true
		case "week":
			return now.AddDate(0, 0, -7*n), end, true
		case "month":
			return now.AddDate(0, -n, 0), end, true
		case "year":
			return now.AddDate(-n, 0, 0), end, true
		}
	}
	// explicit dates
	loc := now.Location()
	sep := func(r rune) bool { return r == '-' || r == '/' || r == '.' }
	parts := strings.FieldsFunc(v, sep)
	nums := make([]int, len(parts))
	for k, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		nums[k] = x
	}
	valid := func(y, m, d int) bool {
		if y < 1601 || y > 9999 || m < 1 || m > 12 || d < 1 || d > 31 {
			return false
		}
		return time.Date(y, time.Month(m), d, 0, 0, 0, 0, loc).Day() == d
	}
	switch len(nums) {
	case 1: // 2026
		if valid(nums[0], 1, 1) {
			s := time.Date(nums[0], 1, 1, 0, 0, 0, 0, loc)
			return s, s.AddDate(1, 0, 0), true
		}
	case 2: // 2026-12  or  12/2026
		y, m := nums[0], nums[1]
		if len(parts[0]) <= 2 {
			y, m = nums[1], nums[0]
		}
		if valid(y, m, 1) {
			s := time.Date(y, time.Month(m), 1, 0, 0, 0, 0, loc)
			return s, s.AddDate(0, 1, 0), true
		}
	case 3: // 2026-12-09  or  9/12/2026 (day first)
		y, m, d := nums[0], nums[1], nums[2]
		if len(parts[0]) <= 2 {
			y, m, d = nums[2], nums[1], nums[0]
		}
		if valid(y, m, d) {
			s := time.Date(y, time.Month(m), d, 0, 0, 0, 0, loc)
			return s, s.AddDate(0, 0, 1), true
		}
	}
	return time.Time{}, time.Time{}, false
}

// splitOp takes a leading comparison operator off a value.
func splitOp(v string) (string, string) {
	for _, op := range []string{">=", "<=", "!=", ">", "<", "="} {
		if strings.HasPrefix(v, op) {
			return op, v[len(op):]
		}
	}
	return "", v
}

func parseDateTerm(field int, v string, neg bool, now time.Time) (metaTerm, bool) {
	const far = int64(1) << 62
	t := metaTerm{field: field, neg: neg}
	if a, b, ok := strings.Cut(v, ".."); ok {
		lo, hi := int64(0), far
		if a != "" {
			s, _, ok := dateRange(a, now)
			if !ok {
				return t, false
			}
			lo = fileTime(s)
		}
		if b != "" {
			_, e, ok := dateRange(b, now)
			if !ok {
				return t, false
			}
			hi = fileTime(e)
		}
		t.lo, t.hi = lo, hi
		return t, true
	}
	op, v := splitOp(v)
	s, e, ok := dateRange(v, now)
	if !ok {
		return t, false
	}
	fs, fe := fileTime(s), fileTime(e)
	switch op {
	case ">":
		t.lo, t.hi = fe, far
	case ">=":
		t.lo, t.hi = fs, far
	case "<":
		t.lo, t.hi = 0, fs
	case "<=":
		t.lo, t.hi = 0, fe
	case "!=":
		t.lo, t.hi, t.neg = fs, fe, !neg
	default:
		t.lo, t.hi = fs, fe
	}
	return t, true
}

func parseSize(v string) (int64, bool) {
	v = strings.ToLower(arDigits.Replace(strings.TrimSpace(v)))
	i := 0
	for i < len(v) && (v[i] >= '0' && v[i] <= '9' || v[i] == '.') {
		i++
	}
	if i == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(v[:i], 64)
	if err != nil {
		return 0, false
	}
	mult := map[string]float64{"": 1, "b": 1, "k": 1 << 10, "kb": 1 << 10, "m": 1 << 20, "mb": 1 << 20,
		"g": 1 << 30, "gb": 1 << 30, "t": 1 << 40, "tb": 1 << 40}[strings.TrimSpace(v[i:])]
	if mult == 0 {
		return 0, false
	}
	return int64(n * mult), true
}

func parseSizeTerm(v string, neg bool) (metaTerm, bool) {
	const far = int64(1) << 62
	t := metaTerm{field: metaSize, neg: neg}
	kb, mb := int64(1<<10), int64(1<<20)
	switch strings.ToLower(v) {
	case "empty", "فارغ":
		t.lo, t.hi = 0, 0
		return t, true
	case "tiny", "صغيرجدا":
		t.lo, t.hi = 1, 10*kb
		return t, true
	case "small", "صغير":
		t.lo, t.hi = 10*kb+1, 100*kb
		return t, true
	case "medium", "متوسط":
		t.lo, t.hi = 100*kb+1, mb
		return t, true
	case "large", "كبير":
		t.lo, t.hi = mb+1, 16*mb
		return t, true
	case "huge", "ضخم":
		t.lo, t.hi = 16*mb+1, 128*mb
		return t, true
	case "gigantic", "عملاق":
		t.lo, t.hi = 128*mb+1, far
		return t, true
	}
	if a, b, ok := strings.Cut(v, ".."); ok {
		lo, hi := int64(0), far
		var ok1, ok2 = true, true
		if a != "" {
			lo, ok1 = parseSize(a)
		}
		if b != "" {
			hi, ok2 = parseSize(b)
		}
		t.lo, t.hi = lo, hi
		return t, ok1 && ok2
	}
	op, v := splitOp(v)
	n, ok := parseSize(v)
	if !ok {
		return t, false
	}
	switch op {
	case ">":
		t.lo, t.hi = n+1, far
	case ">=":
		t.lo, t.hi = n, far
	case "<":
		t.lo, t.hi = 0, n-1
	case "<=":
		t.lo, t.hi = 0, n
	case "!=":
		t.lo, t.hi, t.neg = n, n, !neg
	default:
		t.lo, t.hi = n, n
	}
	return t, true
}

func (t *metaTerm) match(fi fileInfo) bool {
	ok := false
	if fi.ok {
		switch t.field {
		case metaSize:
			if fi.attrs&FILE_ATTRIBUTE_DIRECTORY == 0 {
				ok = fi.size >= t.lo && fi.size <= t.hi
			}
		case metaModified:
			ok = fi.mtime >= t.lo && fi.mtime < t.hi
		case metaCreated:
			ok = fi.ctime >= t.lo && fi.ctime < t.hi
		case metaAccessed:
			ok = fi.atime >= t.lo && fi.atime < t.hi
		}
	}
	return ok != t.neg
}

// isDriveToken reports whether s is a drive such as "c:" or "d:\".
func isDriveToken(s string) (string, bool) {
	s = strings.TrimRight(s, `\/`)
	r := []rune(s)
	if len(r) == 2 && r[1] == ':' && r[0] < 128 && unicode.IsLetter(r[0]) {
		return strings.ToLower(s) + `\`, true
	}
	return "", false
}

// cleanDir turns a user folder into a lower-case path without a trailing slash
// (a drive keeps it: "c:\").
func cleanDir(p string) string {
	p = strings.ToLower(strings.ReplaceAll(strings.Trim(p, `"`), "/", `\`))
	if d, ok := isDriveToken(p); ok {
		return d
	}
	return strings.TrimRight(p, `\`)
}
