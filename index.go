//go:build windows && !installer

package main

import (
	"encoding/binary"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	fDir = 1
	fDel = 2
	fVol = 4
)

const (
	FSCTL_ENUM_USN_DATA      = 0x000900b3
	FSCTL_READ_USN_JOURNAL   = 0x000900bb
	FSCTL_QUERY_USN_JOURNAL  = 0x000900f4
	FSCTL_CREATE_USN_JOURNAL = 0x000900e7

	USN_REASON_FILE_CREATE     = 0x00000100
	USN_REASON_FILE_DELETE     = 0x00000200
	USN_REASON_RENAME_NEW_NAME = 0x00002000

	frnMask = 0x0000FFFFFFFFFFFF
)

// Volume describes one indexed drive.
type Volume struct {
	Letter    string // "C:"
	Root      int32  // global index of the drive entry
	FS        string
	UsesMFT   bool
	handle    syscall.Handle
	journalID uint64
	nextUsn   int64
	rootFRN   uint64
	frn       map[uint64]int32 // masked FRN -> global index
}

// Index holds every file and folder name of all drives.
type Index struct {
	mu      sync.RWMutex
	names   []string
	lowers  []string
	folds   []string // lower case, no diacritics, normalised Arabic
	parents []int32
	flags   []uint8
	order   []int32 // entries sorted by name
	vols    []*Volume
	dirty   atomic.Bool
	stop    chan struct{}
	stopped sync.Once
	Admin   bool
	Took    time.Duration
	Cached  bool
	opts    IndexOptions
}

// IndexOptions controls what goes into the index.
type IndexOptions struct {
	Admin          bool
	ExcludedDrives map[string]bool
	ExtraFolders   []string
	ExcludeHidden  bool
	ExcludeSystem  bool
	ExcludeFolders map[string]bool // lower case full paths without trailing backslash
	ExcludeFiles   []string        // lower case wildcard patterns
	Monitor        bool
}

func (o *IndexOptions) excludedAttr(a uint32) bool {
	return (o.ExcludeHidden && a&2 != 0) || (o.ExcludeSystem && a&4 != 0)
}

func (o *IndexOptions) excludedFile(lower string) bool {
	for _, p := range o.ExcludeFiles {
		if wildMatch(p, lower) {
			return true
		}
	}
	return false
}

func (o *IndexOptions) excludedFolder(lowerPath string) bool {
	if len(o.ExcludeFolders) == 0 {
		return false
	}
	return o.ExcludeFolders[strings.TrimSuffix(lowerPath, `\`)]
}

var indexProgress atomic.Int64

type volData struct {
	names   []string
	lowers  []string
	folds   []string
	parents []int32 // local, -1 for root
	flags   []uint8
	vol     *Volume
}

func (v *volData) add(name string, parent int32, fl uint8) int32 {
	i := int32(len(v.names))
	v.names = append(v.names, name)
	l := strings.ToLower(name)
	v.lowers = append(v.lowers, l)
	v.folds = append(v.folds, foldStr(l, false, true, true))
	v.parents = append(v.parents, parent)
	v.flags = append(v.flags, fl)
	return i
}

func listDrives() []string {
	mask := call(pGetLogicalDrives)
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A'+i)) + ":"
		t := call(pGetDriveTypeW, uintptr(unsafe.Pointer(wstr(letter+`\`))))
		if t == 3 || t == 2 { // DRIVE_FIXED, DRIVE_REMOVABLE
			out = append(out, letter)
		}
	}
	return out
}

func volumeFS(root string) string {
	var fs [64]uint16
	r := call(pGetVolumeInformationW, uintptr(unsafe.Pointer(wstr(root))), 0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&fs[0])), uintptr(len(fs)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(fs[:])
}

// BuildIndex scans all drives in parallel.
func BuildIndex(opts IndexOptions) *Index {
	start := time.Now()
	indexProgress.Store(0)
	var drives []string
	for _, d := range listDrives() {
		if !opts.ExcludedDrives[d] {
			drives = append(drives, d)
		}
	}
	parts := make([]*volData, len(drives)+len(opts.ExtraFolders))
	var wg sync.WaitGroup
	for i, d := range drives {
		wg.Add(1)
		go func(i int, d string) {
			defer wg.Done()
			parts[i] = indexVolume(d, &opts)
		}(i, d)
	}
	for k, f := range opts.ExtraFolders {
		wg.Add(1)
		go func(i int, f string) {
			defer wg.Done()
			f = strings.TrimRight(f, `\/`)
			if f == "" {
				return
			}
			if st, err := os.Stat(f + `\`); err != nil || !st.IsDir() {
				return
			}
			parts[i] = walkIndex(&Volume{Letter: f, FS: "folder", handle: syscall.InvalidHandle}, &opts)
		}(len(drives)+k, f)
	}
	wg.Wait()

	idx := &Index{stop: make(chan struct{}), Admin: opts.Admin, opts: opts}
	for _, p := range parts {
		if p == nil {
			continue
		}
		base := int32(len(idx.names))
		idx.names = append(idx.names, p.names...)
		idx.lowers = append(idx.lowers, p.lowers...)
		idx.folds = append(idx.folds, p.folds...)
		idx.flags = append(idx.flags, p.flags...)
		for _, par := range p.parents {
			if par < 0 {
				idx.parents = append(idx.parents, -1)
			} else {
				idx.parents = append(idx.parents, par+base)
			}
		}
		p.vol.Root = base
		for k, v := range p.vol.frn {
			p.vol.frn[k] = v + base
		}
		idx.vols = append(idx.vols, p.vol)
	}
	idx.order = idx.sortedOrder(len(idx.names))
	idx.Took = time.Since(start)
	return idx
}

func indexVolume(letter string, opts *IndexOptions) *volData {
	fs := volumeFS(letter + `\`)
	if fs == "" {
		return nil
	}
	vol := &Volume{Letter: letter, FS: fs, handle: syscall.InvalidHandle}
	if opts.Admin && strings.EqualFold(fs, "NTFS") {
		if vd, err := mftIndex(vol, opts); err == nil {
			return vd
		}
	}
	return walkIndex(vol, opts)
}

// ---------------- NTFS: read the Master File Table via the USN API ----------------

type usnRec struct {
	frn, parent uint64
	usn         int64
	reason      uint32
	attrs       uint32
	name        string
}

func parseUsn(b []byte) (usnRec, int) {
	var r usnRec
	if len(b) < 8 {
		return r, 0
	}
	recLen := int(binary.LittleEndian.Uint32(b[0:4]))
	if recLen <= 0 || recLen > len(b) {
		return r, 0
	}
	major := binary.LittleEndian.Uint16(b[4:6])
	var nameLen, nameOff int
	switch major {
	case 2:
		if recLen < 60 {
			return r, recLen
		}
		r.frn = binary.LittleEndian.Uint64(b[8:16])
		r.parent = binary.LittleEndian.Uint64(b[16:24])
		r.usn = int64(binary.LittleEndian.Uint64(b[24:32]))
		r.reason = binary.LittleEndian.Uint32(b[40:44])
		r.attrs = binary.LittleEndian.Uint32(b[52:56])
		nameLen = int(binary.LittleEndian.Uint16(b[56:58]))
		nameOff = int(binary.LittleEndian.Uint16(b[58:60]))
	case 3:
		if recLen < 76 {
			return r, recLen
		}
		r.frn = binary.LittleEndian.Uint64(b[8:16])
		r.parent = binary.LittleEndian.Uint64(b[24:32])
		r.usn = int64(binary.LittleEndian.Uint64(b[40:48]))
		r.reason = binary.LittleEndian.Uint32(b[56:60])
		r.attrs = binary.LittleEndian.Uint32(b[68:72])
		nameLen = int(binary.LittleEndian.Uint16(b[72:74]))
		nameOff = int(binary.LittleEndian.Uint16(b[74:76]))
	default:
		return r, recLen
	}
	r.frn &= frnMask
	r.parent &= frnMask
	if nameOff+nameLen <= recLen && nameLen > 0 {
		u := make([]uint16, nameLen/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[nameOff+2*i:])
		}
		r.name = syscall.UTF16ToString(u)
	}
	return r, recLen
}

func queryJournal(h syscall.Handle) (id uint64, next int64, err error) {
	var out [80]byte
	var n uint32
	err = syscall.DeviceIoControl(h, FSCTL_QUERY_USN_JOURNAL, nil, 0, &out[0], uint32(len(out)), &n, nil)
	if err != nil {
		return
	}
	id = binary.LittleEndian.Uint64(out[0:8])
	next = int64(binary.LittleEndian.Uint64(out[16:24]))
	return
}

func mftIndex(vol *Volume, opts *IndexOptions) (*volData, error) {
	h, err := syscall.CreateFile(wstr(`\\.\`+vol.Letter), syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			syscall.CloseHandle(h)
		}
	}()

	jid, next, jerr := queryJournal(h)
	if jerr != nil {
		// Journal not active: create one (same as Everything does).
		var in [16]byte
		binary.LittleEndian.PutUint64(in[0:8], 32<<20)
		binary.LittleEndian.PutUint64(in[8:16], 4<<20)
		var n uint32
		syscall.DeviceIoControl(h, FSCTL_CREATE_USN_JOURNAL, &in[0], 16, nil, 0, &n, nil)
		jid, next, jerr = queryJournal(h)
	}

	// FRN of the root folder
	rootH, err := syscall.CreateFile(wstr(vol.Letter+`\`), 0, 7, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	var bhi syscall.ByHandleFileInformation
	err = syscall.GetFileInformationByHandle(rootH, &bhi)
	syscall.CloseHandle(rootH)
	if err != nil {
		return nil, err
	}
	rootFRN := (uint64(bhi.FileIndexHigh)<<32 | uint64(bhi.FileIndexLow)) & frnMask

	vd := &volData{vol: vol}
	vd.add(vol.Letter, -1, fDir|fVol)
	frnMap := make(map[uint64]int32, 1<<18)
	frnMap[rootFRN] = 0
	var parentFRN []uint64
	var ownFRN []uint64
	var attrs []uint32
	parentFRN = append(parentFRN, 0)
	ownFRN = append(ownFRN, rootFRN)
	attrs = append(attrs, 0)
	skipped := map[uint64]bool{}

	in := make([]byte, 24)
	high := int64(1<<63 - 1)
	if jerr == nil {
		high = next
	}
	binary.LittleEndian.PutUint64(in[16:24], uint64(high))
	out := make([]byte, 1<<20)
	count := 0
	for {
		var n uint32
		err := syscall.DeviceIoControl(h, FSCTL_ENUM_USN_DATA, &in[0], 24, &out[0], uint32(len(out)), &n, nil)
		if err != nil {
			if err == syscall.Errno(38) { // ERROR_HANDLE_EOF
				break
			}
			if count == 0 {
				return nil, err
			}
			break
		}
		if n <= 8 {
			break
		}
		copy(in[0:8], out[0:8])
		off := 8
		for off < int(n) {
			r, l := parseUsn(out[off:n])
			if l == 0 {
				break
			}
			off += l
			if r.name == "" || r.frn == rootFRN {
				continue
			}
			if r.parent == rootFRN && r.name[0] == '$' && r.attrs&6 == 6 {
				skipped[r.frn] = true
				continue
			}
			var fl uint8
			if r.attrs&FILE_ATTRIBUTE_DIRECTORY != 0 {
				fl = fDir
			}
			i := vd.add(r.name, 0, fl)
			frnMap[r.frn] = i
			parentFRN = append(parentFRN, r.parent)
			ownFRN = append(ownFRN, r.frn)
			attrs = append(attrs, r.attrs)
			count++
			if count&4095 == 0 {
				indexProgress.Add(4096)
			}
		}
	}
	indexProgress.Add(int64(count & 4095))

	// resolve parents
	var unresolved []int32
	for i := 1; i < len(vd.names); i++ {
		if p, ok := frnMap[parentFRN[i]]; ok {
			vd.parents[i] = p
		} else {
			unresolved = append(unresolved, int32(i))
		}
	}
	for changed := true; changed; {
		changed = false
		for _, u := range unresolved {
			if vd.flags[u]&fDel == 0 && skipped[parentFRN[u]] {
				vd.flags[u] |= fDel
				skipped[ownFRN[u]] = true
				delete(frnMap, ownFRN[u])
				changed = true
			}
		}
	}
	// exclusions
	for i := 1; i < len(vd.names); i++ {
		if vd.flags[i]&fDel != 0 {
			continue
		}
		switch {
		case opts.excludedAttr(attrs[i]):
			vd.flags[i] |= fDel
		case vd.flags[i]&fDir == 0 && opts.excludedFile(vd.lowers[i]):
			vd.flags[i] |= fDel
		case vd.flags[i]&fDir != 0 && len(opts.ExcludeFolders) > 0 && opts.excludedFolder(vd.localPath(int32(i))):
			vd.flags[i] |= fDel
		}
	}
	// anything whose ancestor chain is deleted is deleted too
	state := make([]uint8, len(vd.names)) // 0 unknown, 1 alive, 2 dead
	state[0] = 1
	var stack []int32
	for i := range vd.names {
		j := int32(i)
		stack = stack[:0]
		for state[j] == 0 {
			if vd.flags[j]&fDel != 0 {
				state[j] = 2
				break
			}
			stack = append(stack, j)
			state[j] = 3 // visiting (guards against cycles)
			j = vd.parents[j]
		}
		res := state[j]
		if res == 3 {
			res = 1 // cycle; treat as alive and attach to root
			vd.parents[stack[len(stack)-1]] = 0
		}
		for _, s := range stack {
			state[s] = res
			if res == 2 {
				vd.flags[s] |= fDel
			}
		}
	}

	vol.UsesMFT = true
	vol.rootFRN = rootFRN
	vol.frn = frnMap
	if jerr == nil {
		vol.handle = h
		vol.journalID = jid
		vol.nextUsn = next
		ok = true
	}
	return vd, nil
}

func (v *volData) localPath(i int32) string {
	var segs []string
	for j := i; j >= 0 && len(segs) < 4096; j = v.parents[j] {
		segs = append(segs, v.lowers[j])
	}
	slices.Reverse(segs)
	return strings.Join(segs, `\`)
}

// ---------------- Fallback: parallel directory walk ----------------

func walkIndex(vol *Volume, opts *IndexOptions) *volData {
	vd := &volData{vol: vol}
	vd.add(vol.Letter, -1, fDir|fVol)
	type job struct {
		path string
		idx  int32
	}
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	stack := []job{{vol.Letter + `\`, 0}}
	active := 0
	workers := runtime.NumCPU() * 2
	if workers < 4 {
		workers = 4
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				for len(stack) == 0 && active > 0 {
					cond.Wait()
				}
				if len(stack) == 0 {
					mu.Unlock()
					cond.Broadcast()
					return
				}
				j := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				active++
				mu.Unlock()

				ents, _ := os.ReadDir(j.path)
				type item struct {
					name    string
					dir     bool
					descend bool
				}
				items := make([]item, 0, len(ents))
				prefix := j.path
				if !strings.HasSuffix(prefix, `\`) {
					prefix += `\`
				}
				for _, e := range ents {
					it := item{name: e.Name(), dir: e.IsDir()}
					var fa uint32
					if info, err := e.Info(); err == nil {
						if a, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
							fa = a.FileAttributes
						}
					}
					if opts.excludedAttr(fa) {
						continue
					}
					if it.dir {
						if opts.excludedFolder(strings.ToLower(prefix + it.name)) {
							continue
						}
						it.descend = e.Type()&os.ModeSymlink == 0 && fa&FILE_ATTRIBUTE_REPARSE == 0
					} else if opts.excludedFile(strings.ToLower(it.name)) {
						continue
					}
					items = append(items, it)
				}
				mu.Lock()
				for _, it := range items {
					var fl uint8
					if it.dir {
						fl = fDir
					}
					i := vd.add(it.name, j.idx, fl)
					if it.descend {
						stack = append(stack, job{prefix + it.name, i})
					}
				}
				active--
				mu.Unlock()
				cond.Broadcast()
				indexProgress.Add(int64(len(items)))
			}
		}()
	}
	wg.Wait()
	return vd
}

// ---------------- sorting ----------------

// sortedOrder returns the non-deleted entries [0,n) sorted by name. Caller holds a lock.
func (idx *Index) sortedOrder(n int) []int32 {
	var roots []int32
	for _, v := range idx.vols {
		roots = append(roots, v.Root)
	}
	return sortOrder(idx.names[:n], idx.lowers[:n], idx.flags[:n], roots)
}

// sortOrder sorts entries by name with a parallel merge sort.
func sortOrder(names, lowers []string, flags []uint8, volRoots []int32) []int32 {
	n := len(names)
	cmp := func(a, b int32) int {
		if c := strings.Compare(lowers[a], lowers[b]); c != 0 {
			return c
		}
		return strings.Compare(names[a], names[b])
	}
	ord := make([]int32, 0, n)
	for i := 0; i < n; i++ {
		if flags[i]&(fDel|fVol) == 0 {
			ord = append(ord, int32(i))
		}
	}
	p := runtime.NumCPU()
	if p < 1 || len(ord) < 50000 {
		p = 1
	}
	chunks := make([][]int32, p)
	size := (len(ord) + p - 1) / p
	var wg sync.WaitGroup
	for c := 0; c < p; c++ {
		a, b := min(c*size, len(ord)), min((c+1)*size, len(ord))
		chunks[c] = ord[a:b]
		wg.Add(1)
		go func(s []int32) { defer wg.Done(); slices.SortFunc(s, cmp) }(chunks[c])
	}
	wg.Wait()
	for len(chunks) > 1 {
		next := make([][]int32, (len(chunks)+1)/2)
		var wg2 sync.WaitGroup
		for i := 0; i < len(chunks); i += 2 {
			if i+1 == len(chunks) {
				next[i/2] = chunks[i]
				continue
			}
			wg2.Add(1)
			go func(i int) {
				defer wg2.Done()
				a, b := chunks[i], chunks[i+1]
				m := make([]int32, 0, len(a)+len(b))
				x, y := 0, 0
				for x < len(a) && y < len(b) {
					if cmp(a[x], b[y]) <= 0 {
						m = append(m, a[x])
						x++
					} else {
						m = append(m, b[y])
						y++
					}
				}
				m = append(m, a[x:]...)
				m = append(m, b[y:]...)
				next[i/2] = m
			}(i)
		}
		wg2.Wait()
		chunks = next
	}
	var res []int32
	for _, r := range volRoots {
		if int(r) < n && flags[r]&fDel == 0 {
			res = append(res, r)
		}
	}
	if len(chunks) == 1 {
		res = append(res, chunks[0]...)
	}
	return res
}

// ---------------- paths ----------------

func (idx *Index) pathNoLock(i int32, lower bool) string {
	if lower {
		return idx.pathFrom(i, idx.lowers)
	}
	return idx.pathFrom(i, idx.names)
}

func (idx *Index) pathFrom(i int32, src []string) string {
	var parts [64]string
	segs := parts[:0]
	n := 0
	for j := i; j >= 0 && len(segs) < 4096; j = idx.parents[j] {
		segs = append(segs, src[j])
		n += len(src[j]) + 1
	}
	var b strings.Builder
	b.Grow(n)
	for k := len(segs) - 1; k >= 0; k-- {
		b.WriteString(segs[k])
		if k > 0 {
			b.WriteByte('\\')
		}
	}
	s := b.String()
	if len(segs) == 1 {
		s += `\`
	}
	return s
}

// Entry returns the name, the parent folder path and the flags of an entry.
func (idx *Index) Entry(i int32) (name, folder string, fl uint8) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if int(i) >= len(idx.names) {
		return "", "", fDel
	}
	name = idx.names[i]
	fl = idx.flags[i]
	if p := idx.parents[i]; p >= 0 {
		folder = idx.pathNoLock(p, false)
		folder = strings.TrimSuffix(folder, `\`)
		if !strings.Contains(folder, `\`) {
			folder += `\`
		}
	}
	if fl&fVol != 0 {
		name = idx.names[i] + `\`
	}
	return
}

func (idx *Index) FullPath(i int32) string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if int(i) >= len(idx.names) {
		return ""
	}
	return idx.pathNoLock(i, false)
}

func (idx *Index) Count() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.order)
}

// ---------------- live updates through the USN journal ----------------

func (idx *Index) StartWatching(notify func()) {
	for _, v := range idx.vols {
		if v.handle != syscall.InvalidHandle && v.journalID != 0 {
			if idx.opts.Monitor {
				go idx.watch(v, notify)
			} else {
				syscall.CloseHandle(v.handle)
				v.handle = syscall.InvalidHandle
			}
		}
	}
	go idx.resorter()
}

func (idx *Index) Close() {
	idx.stopped.Do(func() { close(idx.stop) })
}

func (idx *Index) resorter() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-idx.stop:
			return
		case <-t.C:
		}
		if !idx.dirty.Swap(false) {
			continue
		}
		idx.mu.RLock()
		n := len(idx.names)
		names := append([]string(nil), idx.names...)
		lowers := append([]string(nil), idx.lowers...)
		flags := append([]uint8(nil), idx.flags...)
		var roots []int32
		for _, v := range idx.vols {
			roots = append(roots, v.Root)
		}
		idx.mu.RUnlock()
		ord := sortOrder(names, lowers, flags, roots)
		idx.mu.Lock()
		for i := n; i < len(idx.names); i++ {
			if idx.flags[i]&fDel == 0 {
				ord = append(ord, int32(i))
			}
		}
		idx.order = ord
		idx.mu.Unlock()
	}
}

func (idx *Index) watch(v *Volume, notify func()) {
	defer syscall.CloseHandle(v.handle)
	out := make([]byte, 64<<10)
	in := make([]byte, 40)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-idx.stop:
			return
		case <-t.C:
		}
		changed := false
		for round := 0; round < 50; round++ {
			binary.LittleEndian.PutUint64(in[0:8], uint64(v.nextUsn))
			binary.LittleEndian.PutUint32(in[8:12], 0xFFFFFFFF) // all reasons
			binary.LittleEndian.PutUint32(in[12:16], 0)
			binary.LittleEndian.PutUint64(in[16:24], 0)
			binary.LittleEndian.PutUint64(in[24:32], 0)
			binary.LittleEndian.PutUint64(in[32:40], v.journalID)
			var n uint32
			err := syscall.DeviceIoControl(v.handle, FSCTL_READ_USN_JOURNAL, &in[0], 40, &out[0], uint32(len(out)), &n, nil)
			if err != nil {
				if id, next, e := queryJournal(v.handle); e == nil {
					v.journalID, v.nextUsn = id, next
				}
				break
			}
			if n < 8 {
				break
			}
			newNext := int64(binary.LittleEndian.Uint64(out[0:8]))
			if n > 8 {
				var recs []usnRec
				off := 8
				for off < int(n) {
					r, l := parseUsn(out[off:n])
					if l == 0 {
						break
					}
					off += l
					recs = append(recs, r)
				}
				if idx.apply(v, recs) {
					changed = true
				}
			}
			if newNext == v.nextUsn {
				break
			}
			v.nextUsn = newNext
		}
		if changed {
			idx.dirty.Store(true)
			notify()
		}
	}
}

func (idx *Index) apply(v *Volume, recs []usnRec) bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	changed := false
	for _, r := range recs {
		if r.reason&USN_REASON_FILE_DELETE != 0 {
			if i, ok := v.frn[r.frn]; ok {
				idx.flags[i] |= fDel
				delete(v.frn, r.frn)
				changed = true
			}
			continue
		}
		if r.reason&(USN_REASON_FILE_CREATE|USN_REASON_RENAME_NEW_NAME) == 0 || r.name == "" {
			continue
		}
		var pi int32
		if r.parent == v.rootFRN {
			pi = v.Root
		} else {
			p, ok := v.frn[r.parent]
			if !ok || idx.flags[p]&fDel != 0 {
				continue
			}
			pi = p
		}
		var fl uint8
		if r.attrs&FILE_ATTRIBUTE_DIRECTORY != 0 {
			fl = fDir
		}
		lower := strings.ToLower(r.name)
		if i, ok := v.frn[r.frn]; ok {
			if idx.names[i] != r.name || idx.parents[i] != pi {
				idx.names[i] = r.name
				idx.lowers[i] = lower
				idx.folds[i] = foldStr(lower, false, true, true)
				idx.parents[i] = pi
				changed = true
			}
			continue
		}
		o := &idx.opts
		if o.excludedAttr(r.attrs) || (fl == 0 && o.excludedFile(lower)) ||
			(fl != 0 && len(o.ExcludeFolders) > 0 && o.excludedFolder(idx.pathNoLock(pi, true)+`\`+lower)) {
			continue
		}
		i := int32(len(idx.names))
		idx.names = append(idx.names, r.name)
		idx.lowers = append(idx.lowers, lower)
		idx.folds = append(idx.folds, foldStr(lower, false, true, true))
		idx.parents = append(idx.parents, pi)
		idx.flags = append(idx.flags, fl)
		idx.order = append(idx.order, i)
		v.frn[r.frn] = i
		changed = true
	}
	return changed
}
