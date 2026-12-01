//go:build windows && !installer

package main

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	tSub = iota
	tWild
	tPath
	tPathWild
	tExt
	tRegex
)

type term struct {
	kind int
	neg  bool
	s    string
	exts []string
	re   *regexp.Regexp
}

// SearchOptions are the "Search" menu toggles.
type SearchOptions struct {
	Case       bool
	WholeWord  bool
	Path       bool
	Diacritics bool
	NormArabic bool
	Regex      bool
	Filter     int
}

type filterDef struct {
	name    string
	exts    string
	folders bool
}

var filterDefs = []filterDef{
	{name: "الكل"},
	{name: "صوت", exts: "mp3;wav;wma;flac;aac;ogg;oga;m4a;opus;mid;midi;aiff;aif;ape;amr;mka"},
	{name: "مضغوط", exts: "zip;rar;7z;tar;gz;tgz;bz2;xz;iso;cab;arj;lzh;z;zst;lz;img"},
	{name: "مستندات", exts: "doc;docx;docm;dot;dotx;pdf;txt;rtf;odt;ods;odp;xls;xlsx;xlsm;xlsb;csv;ppt;pptx;pps;ppsx;md;html;htm;xml;json;epub;chm;wps;wpd;pages;key;numbers;log;ini"},
	{name: "تنفيذي", exts: "exe;msi;bat;cmd;com;ps1;vbs;scr;cpl;msc;jar;appx;msix;reg"},
	{name: "مجلدات", folders: true},
	{name: "صور", exts: "jpg;jpeg;jpe;jfif;png;gif;bmp;dib;tif;tiff;webp;ico;heic;heif;svg;psd;raw;cr2;nef;dng;arw;avif"},
	{name: "فيديو", exts: "mp4;mkv;avi;mov;wmv;flv;webm;m4v;mpg;mpeg;3gp;ts;mts;m2ts;vob;rm;rmvb;ogv"},
}

type query struct {
	terms     []term
	onlyFiles bool
	onlyDirs  bool
	re        *regexp.Regexp // whole-query regex mode
	err       string
}

func tokenize(q string) []string {
	var toks []string
	var cur strings.Builder
	inQ := false
	for _, r := range q {
		switch {
		case r == '"':
			inQ = !inQ
		case (r == ' ' || r == '\t') && !inQ:
			if cur.Len() > 0 {
				toks = append(toks, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		toks = append(toks, cur.String())
	}
	return toks
}

func compileRe(pat string, o SearchOptions) (*regexp.Regexp, error) {
	if !o.Case {
		pat = "(?i)" + pat
	}
	return regexp.Compile(pat)
}

func parseQuery(text string, o SearchOptions) query {
	var res query
	if o.Filter > 0 && o.Filter < len(filterDefs) {
		f := filterDefs[o.Filter]
		if f.folders {
			res.onlyDirs = true
		} else {
			res.terms = append(res.terms, term{kind: tExt, exts: splitList(f.exts)})
		}
	}
	if o.Regex {
		if strings.TrimSpace(text) != "" {
			re, err := compileRe(text, o)
			if err != nil {
				res.err = "تعبير نمطي غير صحيح"
				res.re = regexp.MustCompile(`$^.`) // matches nothing
			} else {
				res.re = re
			}
		}
		return res
	}
	for _, tok := range tokenize(text) {
		neg := false
		if strings.HasPrefix(tok, "!") && len(tok) > 1 {
			neg = true
			tok = tok[1:]
		}
		lt := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(lt, "ext:"):
			var exts []string
			for _, e := range splitList(lt[4:]) {
				exts = append(exts, strings.TrimPrefix(e, "."))
			}
			if len(exts) > 0 {
				res.terms = append(res.terms, term{kind: tExt, neg: neg, exts: exts})
			}
			continue
		case strings.HasPrefix(lt, "regex:"):
			if re, err := compileRe(tok[6:], o); err == nil {
				res.terms = append(res.terms, term{kind: tRegex, neg: neg, re: re})
			} else {
				res.err = "تعبير نمطي غير صحيح"
			}
			continue
		case strings.HasPrefix(lt, "file:"):
			res.onlyFiles = true
			tok = tok[5:]
		case strings.HasPrefix(lt, "folder:"):
			res.onlyDirs = true
			tok = tok[7:]
		}
		if tok == "" {
			continue
		}
		s := foldStr(tok, !o.Case, !o.Diacritics, o.NormArabic)
		t := term{neg: neg, s: s}
		wild := strings.ContainsAny(s, "*?")
		path := strings.Contains(s, `\`) || strings.Contains(s, "/")
		if path {
			t.s = strings.ReplaceAll(s, "/", `\`)
		}
		switch {
		case path && wild:
			t.kind = tPathWild
		case path:
			t.kind = tPath
		case wild:
			t.kind = tWild
		default:
			t.kind = tSub
		}
		res.terms = append(res.terms, t)
	}
	return res
}

type matcher struct {
	idx    *Index
	q      query
	o      SearchOptions
	keySrc []string
}

func newMatcher(idx *Index, q query, o SearchOptions) *matcher {
	m := &matcher{idx: idx, q: q, o: o}
	switch {
	case !o.Case && !o.Diacritics && o.NormArabic:
		m.keySrc = idx.folds
	case !o.Case && o.Diacritics && !o.NormArabic:
		m.keySrc = idx.lowers
	case o.Case && o.Diacritics && !o.NormArabic:
		m.keySrc = idx.names
	}
	return m
}

func (m *matcher) nameKey(i int32) string {
	if m.keySrc != nil {
		return m.keySrc[i]
	}
	return foldStr(m.idx.names[i], !m.o.Case, !m.o.Diacritics, m.o.NormArabic)
}

func (m *matcher) pathKey(i int32) string {
	if m.keySrc != nil {
		return m.idx.pathFrom(i, m.keySrc)
	}
	return foldStr(m.idx.pathFrom(i, m.idx.names), !m.o.Case, !m.o.Diacritics, m.o.NormArabic)
}

func (m *matcher) match(i int32) bool {
	idx := m.idx
	fl := idx.flags[i]
	if m.q.onlyFiles && fl&fDir != 0 {
		return false
	}
	if m.q.onlyDirs && fl&fDir == 0 {
		return false
	}
	if m.q.re != nil {
		target := idx.names[i]
		if m.o.Path {
			target = idx.pathFrom(i, idx.names)
		}
		if !m.q.re.MatchString(target) {
			return false
		}
	}
	var name, path string
	var haveName, havePath bool
	getName := func() string {
		if !haveName {
			name, haveName = m.nameKey(i), true
		}
		return name
	}
	getPath := func() string {
		if !havePath {
			path, havePath = m.pathKey(i), true
		}
		return path
	}
	for k := range m.q.terms {
		t := &m.q.terms[k]
		var ok bool
		switch t.kind {
		case tSub:
			h := ""
			if m.o.Path {
				h = getPath()
			} else {
				h = getName()
			}
			if m.o.WholeWord {
				ok = containsWord(h, t.s)
			} else {
				ok = strings.Contains(h, t.s)
			}
		case tWild:
			if m.o.Path {
				ok = wildMatch(t.s, getPath())
			} else {
				ok = wildMatch(t.s, getName())
			}
		case tPath:
			if m.o.WholeWord {
				ok = containsWord(getPath(), t.s)
			} else {
				ok = strings.Contains(getPath(), t.s)
			}
		case tPathWild:
			ok = wildMatch(t.s, getPath())
		case tExt:
			if fl&fDir == 0 {
				e := extOf(idx.lowers[i])
				for _, x := range t.exts {
					if x == e || (strings.ContainsAny(x, "*?") && wildMatch(x, e)) {
						ok = true
						break
					}
				}
			}
		case tRegex:
			target := idx.names[i]
			if m.o.Path {
				target = idx.pathFrom(i, idx.names)
			}
			ok = t.re.MatchString(target)
		}
		if ok == t.neg {
			return false
		}
	}
	return true
}

// Sort / column ids
const (
	colName = iota
	colPath
	colSize
	colExt
	colType
	colModified
	colCreated
	colAccessed
	colAttrs
	colRuns
	colCount
)

type fileInfo struct {
	ok    bool
	size  int64
	mtime int64 // 100ns since 1601
	ctime int64
	atime int64
	attrs uint32
}

func ft(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }

func statPath(p string) fileInfo {
	var d syscall.Win32FileAttributeData
	pp, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return fileInfo{}
	}
	if syscall.GetFileAttributesEx(pp, syscall.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&d))) != nil {
		return fileInfo{}
	}
	return fileInfo{
		ok:    true,
		size:  int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow),
		mtime: ft(d.LastWriteTime),
		ctime: ft(d.CreationTime),
		atime: ft(d.LastAccessTime),
		attrs: d.FileAttributes,
	}
}

// SearchResult is what a search returns.
type SearchResult struct {
	Rows []int32
	Note string
}

// Search runs a query; returns ok=false if cancelled.
func (idx *Index) Search(text string, o SearchOptions, gen int64, cur *atomic.Int64, sortCol int, desc bool, runs map[string]int) (SearchResult, bool) {
	q := parseQuery(text, o)
	var out SearchResult
	out.Note = q.err
	idx.mu.RLock()
	m := newMatcher(idx, q, o)
	all := len(q.terms) == 0 && q.re == nil && !q.onlyDirs && !q.onlyFiles
	order := idx.order
	p := runtime.NumCPU()
	if len(order) < 20000 {
		p = 1
	}
	parts := make([][]int32, p)
	size := (len(order) + p - 1) / p
	var cancelled atomic.Bool
	var wg sync.WaitGroup
	for c := 0; c < p; c++ {
		a, b := min(c*size, len(order)), min((c+1)*size, len(order))
		wg.Add(1)
		go func(c int, seg []int32) {
			defer wg.Done()
			var local []int32
			for j, i := range seg {
				if j&8191 == 0 && cur.Load() != gen {
					cancelled.Store(true)
					return
				}
				if idx.flags[i]&fDel != 0 {
					continue
				}
				if all || m.match(i) {
					local = append(local, i)
				}
			}
			parts[c] = local
		}(c, order[a:b])
	}
	wg.Wait()
	if cancelled.Load() {
		idx.mu.RUnlock()
		return out, false
	}
	total := 0
	for _, pt := range parts {
		total += len(pt)
	}
	res := make([]int32, 0, total)
	for _, pt := range parts {
		res = append(res, pt...)
	}

	var keys []string
	var ints []int64
	var paths []string
	switch sortCol {
	case colPath:
		keys = make([]string, len(res))
		for k, i := range res {
			keys[k] = idx.pathNoLock(i, true)
		}
	case colExt, colType:
		keys = make([]string, len(res))
		for k, i := range res {
			if idx.flags[i]&fDir != 0 {
				keys[k] = ""
			} else {
				keys[k] = "\x01" + extOf(idx.lowers[i])
			}
		}
	case colRuns:
		ints = make([]int64, len(res))
		if len(runs) > 0 {
			for k, i := range res {
				ints[k] = int64(runs[idx.pathNoLock(i, true)])
			}
		}
	case colSize, colModified, colCreated, colAccessed, colAttrs:
		if len(res) <= 300000 {
			paths = make([]string, len(res))
			for k, i := range res {
				paths[k] = idx.pathNoLock(i, false)
			}
		} else {
			out.Note = "النتائج كثيرة جداً للترتيب بهذا العمود، ضيّق البحث"
		}
	}
	idx.mu.RUnlock()

	if paths != nil {
		infos := make([]fileInfo, len(paths))
		var next atomic.Int64
		var wg2 sync.WaitGroup
		for w := 0; w < runtime.NumCPU()*2; w++ {
			wg2.Add(1)
			go func() {
				defer wg2.Done()
				for {
					k := int(next.Add(1) - 1)
					if k >= len(paths) || (k&1023 == 0 && cur.Load() != gen) {
						return
					}
					infos[k] = statPath(paths[k])
				}
			}()
		}
		wg2.Wait()
		if cur.Load() != gen {
			return out, false
		}
		ints = make([]int64, len(res))
		for k, fi := range infos {
			switch sortCol {
			case colSize:
				ints[k] = fi.size
				if !fi.ok || fi.attrs&FILE_ATTRIBUTE_DIRECTORY != 0 {
					ints[k] = -1
				}
			case colModified:
				ints[k] = fi.mtime
			case colCreated:
				ints[k] = fi.ctime
			case colAccessed:
				ints[k] = fi.atime
			case colAttrs:
				ints[k] = int64(fi.attrs)
			}
		}
	}
	if keys != nil || ints != nil {
		pos := make([]int, len(res))
		for k := range pos {
			pos[k] = k
		}
		if keys != nil {
			slices.SortStableFunc(pos, func(a, b int) int { return strings.Compare(keys[a], keys[b]) })
		} else {
			slices.SortStableFunc(pos, func(a, b int) int {
				switch {
				case ints[a] < ints[b]:
					return -1
				case ints[a] > ints[b]:
					return 1
				}
				return 0
			})
		}
		sorted := make([]int32, len(res))
		for k, pi := range pos {
			sorted[k] = res[pi]
		}
		res = sorted
	}
	if desc {
		slices.Reverse(res)
	}
	out.Rows = res
	return out, true
}
