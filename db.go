//go:build windows && !installer

package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
)

const dbMagic = "SHALABIDB2\n"

// SaveDB writes the index to disk so the next start is instant.
func (idx *Index) SaveDB(path string) error {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	var b [8]byte
	u32 := func(v uint32) { binary.LittleEndian.PutUint32(b[:4], v); w.Write(b[:4]) }
	w.WriteString(dbMagic)
	u32(uint32(len(idx.names)))
	for i, n := range idx.names {
		u32(uint32(idx.parents[i]))
		w.WriteByte(idx.flags[i])
		binary.LittleEndian.PutUint16(b[:2], uint16(len(n)))
		w.Write(b[:2])
		w.WriteString(n)
	}
	u32(uint32(len(idx.order)))
	for _, o := range idx.order {
		u32(uint32(o))
	}
	u32(uint32(len(idx.vols)))
	for _, v := range idx.vols {
		binary.LittleEndian.PutUint16(b[:2], uint16(len(v.Letter)))
		w.Write(b[:2])
		w.WriteString(v.Letter)
		u32(uint32(v.Root))
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	os.Remove(path)
	return os.Rename(tmp, path)
}

// LoadDB reads a saved index.
func LoadDB(path string) (*Index, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	magic := make([]byte, len(dbMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != dbMagic {
		return nil, errors.New("bad db")
	}
	var b [8]byte
	var rerr error
	u32 := func() uint32 {
		if _, err := io.ReadFull(r, b[:4]); err != nil {
			rerr = err
		}
		return binary.LittleEndian.Uint32(b[:4])
	}
	n := int(u32())
	if rerr != nil || n > 200_000_000 {
		return nil, errors.New("bad db")
	}
	idx := &Index{stop: make(chan struct{}), Cached: true}
	idx.names = make([]string, n)
	idx.parents = make([]int32, n)
	idx.flags = make([]uint8, n)
	buf := make([]byte, 65536)
	for i := 0; i < n; i++ {
		idx.parents[i] = int32(u32())
		fl, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		idx.flags[i] = fl
		if _, err := io.ReadFull(r, b[:2]); err != nil {
			return nil, err
		}
		l := int(binary.LittleEndian.Uint16(b[:2]))
		if _, err := io.ReadFull(r, buf[:l]); err != nil {
			return nil, err
		}
		idx.names[i] = string(buf[:l])
		if p := idx.parents[i]; p >= int32(n) || p < -1 {
			return nil, errors.New("bad db")
		}
	}
	no := int(u32())
	if rerr != nil || no > n {
		return nil, errors.New("bad db")
	}
	idx.order = make([]int32, no)
	for k := range idx.order {
		v := u32()
		if int(v) >= n {
			return nil, errors.New("bad db")
		}
		idx.order[k] = int32(v)
	}
	nv := int(u32())
	for k := 0; k < nv && rerr == nil; k++ {
		if _, err := io.ReadFull(r, b[:2]); err != nil {
			return nil, err
		}
		l := int(binary.LittleEndian.Uint16(b[:2]))
		if _, err := io.ReadFull(r, buf[:l]); err != nil {
			return nil, err
		}
		v := &Volume{Letter: string(buf[:l]), handle: syscall.InvalidHandle}
		v.Root = int32(u32())
		idx.vols = append(idx.vols, v)
	}
	if rerr != nil {
		return nil, rerr
	}
	idx.lowers = make([]string, n)
	idx.folds = make([]string, n)
	p := runtime.NumCPU()
	size := (n + p - 1) / p
	var wg sync.WaitGroup
	for c := 0; c < p; c++ {
		a, e := min(c*size, n), min((c+1)*size, n)
		wg.Add(1)
		go func(a, e int) {
			defer wg.Done()
			for i := a; i < e; i++ {
				l := strings.ToLower(idx.names[i])
				idx.lowers[i] = l
				idx.folds[i] = foldStr(l, false, true, true)
			}
		}(a, e)
	}
	wg.Wait()
	return idx, nil
}
