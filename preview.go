//go:build windows && !installer

package main

// Preview pane (like Everything's View > Preview): uses the same Windows
// preview handlers as File Explorer, falls back to shell thumbnails for
// images/videos and to a plain text view for text files.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

var (
	shlwapi                      = syscall.NewLazyDLL("shlwapi.dll")
	msimg32                      = syscall.NewLazyDLL("msimg32.dll")
	pAssocQueryStringW           = shlwapi.NewProc("AssocQueryStringW")
	pSHCreateStreamOnFileEx      = shlwapi.NewProc("SHCreateStreamOnFileEx")
	pSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	pCLSIDFromString             = ole32.NewProc("CLSIDFromString")
	pCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	pBeginPaint                  = user32.NewProc("BeginPaint")
	pEndPaint                    = user32.NewProc("EndPaint")
	pFillRect                    = user32.NewProc("FillRect")
	pDrawTextW                   = user32.NewProc("DrawTextW")
	pSetCursor                   = user32.NewProc("SetCursor")
	pSetCapture                  = user32.NewProc("SetCapture")
	pReleaseCapture              = user32.NewProc("ReleaseCapture")
	pScreenToClient              = user32.NewProc("ScreenToClient")
	pGetSysColor                 = user32.NewProc("GetSysColor")
	pCreateCompatibleDC          = gdi32.NewProc("CreateCompatibleDC")
	pSelectObject                = gdi32.NewProc("SelectObject")
	pDeleteDC                    = gdi32.NewProc("DeleteDC")
	pDeleteObject                = gdi32.NewProc("DeleteObject")
	pStretchBlt                  = gdi32.NewProc("StretchBlt")
	pSetStretchBltMode           = gdi32.NewProc("SetStretchBltMode")
	pSetBkModeP                  = gdi32.NewProc("SetBkMode")
	pSetTextColor                = gdi32.NewProc("SetTextColor")
	pGetObjectW                  = gdi32.NewProc("GetObjectW")
	pAlphaBlend                  = msimg32.NewProc("AlphaBlend")
	pMultiByteToWideChar         = kernel32.NewProc("MultiByteToWideChar")
)

type GUID struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

func mustGUID(s string) GUID {
	s = strings.Trim(s, "{}")
	h := strings.ReplaceAll(s, "-", "")
	b := make([]byte, 16)
	for i := 0; i < 16; i++ {
		v, _ := strconv.ParseUint(h[2*i:2*i+2], 16, 8)
		b[i] = byte(v)
	}
	var g GUID
	g.Data1 = uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	g.Data2 = uint16(b[4])<<8 | uint16(b[5])
	g.Data3 = uint16(b[6])<<8 | uint16(b[7])
	copy(g.Data4[:], b[8:])
	return g
}

var (
	iidPreviewHandler        = mustGUID("8895b1c6-b41f-4c1c-a562-0d564250836f")
	iidInitWithStream        = mustGUID("b824b49d-22ac-4161-ac8a-9916e8fa3f7f")
	iidInitWithFile          = mustGUID("b7d14566-0509-4cce-a71f-0a554233bd9b")
	iidInitWithItem          = mustGUID("7f73be3f-fb79-493c-a6c7-7ee14e245841")
	iidShellItem             = mustGUID("43826d1e-e718-42ee-bc55-a1e261c37bfe")
	iidShellItemImageFactory = mustGUID("bcc18b79-ba16-442f-80c4-8a59c30c463b")
)

// comCall calls method idx of a COM object's vtable.
//
//go:uintptrescapes
func comCall(obj uintptr, idx int, a ...uintptr) uintptr {
	vt := *(*[32]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(obj))))
	args := append([]uintptr{obj}, a...)
	r, _, _ := syscall.SyscallN(vt[idx], args...)
	return r
}

func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type BITMAP struct {
	BmType       int32
	BmWidth      int32
	BmHeight     int32
	BmWidthBytes int32
	BmPlanes     uint16
	BmBitsPixel  uint16
	BmBits       uintptr
}

const previewClass = "ShalabiPreviewPane"

var (
	hPreview, hPrevText            uintptr
	prevHandler                    uintptr
	prevBitmap                     uintptr
	prevBmpW, prevBmpH             int32
	prevBmpAlpha                   bool
	prevPath                       string
	prevName, prevLine1, prevLine2 string
	prevMsg                        string
	handlerCache                   = map[string]string{}
	hFontMono                      uintptr
	splitDragging                  bool
)

func registerPreviewClass() {
	wc := WNDCLASSEXW{
		LpfnWndProc:   syscall.NewCallback(previewProc),
		HInstance:     hInst,
		HCursor:       call(pLoadCursorW, 0, 32512),
		HbrBackground: 6, // COLOR_WINDOW+1
		LpszClassName: wstr(previewClass),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
}

func createPreviewPane(parent uintptr) {
	hPreview = call(pCreateWindowExW, WS_EX_CLIENTEDGE, uintptr(unsafe.Pointer(wstr(previewClass))), 0,
		WS_CHILD|WS_CLIPCHILDREN, 0, 0, 100, 100, parent, 0, hInst, 0)
	hFontMono = call(pCreateFontW, uintptr(int64(-(10 * dpi / 72))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(wstr("Consolas"))))
	hPrevText = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(wstr("EDIT"))), 0,
		WS_CHILD|0x4|0x800|0x00200000|0x00100000|0x40|0x80, // MULTILINE|READONLY|VSCROLL|HSCROLL|AUTOVSCROLL|AUTOHSCROLL
		0, 0, 10, 10, hPreview, 0, hInst, 0)
	sendMsg(hPrevText, WM_SETFONT, hFontMono, 1)
	sendMsg(hPrevText, 0x00C5, 0, 0) // EM_SETLIMITTEXT: no limit
}

// infoHeight is the strip at the bottom with name/size/date.
func infoHeight() int32 { return scale(58) }

func previewArea() RECT {
	var rc RECT
	call(pGetClientRect, hPreview, uintptr(unsafe.Pointer(&rc)))
	rc.Bottom -= infoHeight()
	if rc.Bottom < rc.Top {
		rc.Bottom = rc.Top
	}
	return rc
}

func previewClear() {
	if prevHandler != 0 {
		comCall(prevHandler, 6) // Unload
		comRelease(prevHandler)
		prevHandler = 0
	}
	if prevBitmap != 0 {
		call(pDeleteObject, prevBitmap)
		prevBitmap = 0
	}
	if hPrevText != 0 {
		call(pShowWindow, hPrevText, SW_HIDE)
		call(pSetWindowTextW, hPrevText, uintptr(unsafe.Pointer(wstr(""))))
	}
	prevPath, prevName, prevLine1, prevLine2, prevMsg = "", "", "", "", ""
	if hPreview != 0 {
		call(pInvalidateRect, hPreview, 0, 1)
	}
}

func handlerFor(ext string) string {
	ext = strings.ToLower(ext)
	if ext == "" {
		return ""
	}
	if c, ok := handlerCache[ext]; ok {
		return c
	}
	buf := make([]uint16, 128)
	n := uint32(len(buf))
	r := call(pAssocQueryStringW, 0, 16 /*ASSOCSTR_SHELLEXTENSION*/, uintptr(unsafe.Pointer(wstr(ext))),
		uintptr(unsafe.Pointer(wstr("{8895b1c6-b41f-4c1c-a562-0d564250836f}"))),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	c := ""
	if r == 0 {
		c = syscall.UTF16ToString(buf)
	}
	handlerCache[ext] = c
	return c
}

func tryHandler(clsidStr, path string) bool {
	var clsid GUID
	if call(pCLSIDFromString, uintptr(unsafe.Pointer(wstr(clsidStr))), uintptr(unsafe.Pointer(&clsid))) != 0 {
		return false
	}
	var ph uintptr
	if call(pCoCreateInstance, uintptr(unsafe.Pointer(&clsid)), 0, 0x1|0x4, // INPROC | LOCAL_SERVER
		uintptr(unsafe.Pointer(&iidPreviewHandler)), uintptr(unsafe.Pointer(&ph))) != 0 || ph == 0 {
		return false
	}
	ok := false
	var p uintptr
	if comCall(ph, 0, uintptr(unsafe.Pointer(&iidInitWithStream)), uintptr(unsafe.Pointer(&p))) == 0 && p != 0 {
		var stm uintptr
		if call(pSHCreateStreamOnFileEx, uintptr(unsafe.Pointer(wstr(path))), 0x40 /*STGM_SHARE_DENY_NONE|READ*/, 0, 0, 0,
			uintptr(unsafe.Pointer(&stm))) == 0 && stm != 0 {
			ok = comCall(p, 3, stm, 0) == 0
			comRelease(stm)
		}
		comRelease(p)
	}
	if !ok {
		p = 0
		if comCall(ph, 0, uintptr(unsafe.Pointer(&iidInitWithFile)), uintptr(unsafe.Pointer(&p))) == 0 && p != 0 {
			ok = comCall(p, 3, uintptr(unsafe.Pointer(wstr(path))), 0) == 0
			comRelease(p)
		}
	}
	if !ok {
		p = 0
		if comCall(ph, 0, uintptr(unsafe.Pointer(&iidInitWithItem)), uintptr(unsafe.Pointer(&p))) == 0 && p != 0 {
			var item uintptr
			if call(pSHCreateItemFromParsingName, uintptr(unsafe.Pointer(wstr(path))), 0,
				uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))) == 0 && item != 0 {
				ok = comCall(p, 3, item, 0) == 0
				comRelease(item)
			}
			comRelease(p)
		}
	}
	if !ok {
		comRelease(ph)
		return false
	}
	focus := call(pGetFocus)
	rc := previewArea()
	comCall(ph, 3, hPreview, uintptr(unsafe.Pointer(&rc))) // SetWindow
	if comCall(ph, 5) != 0 {                               // DoPreview
		comCall(ph, 6)
		comRelease(ph)
		return false
	}
	prevHandler = ph
	if focus != 0 {
		call(pSetFocus, focus) // preview handlers like to steal focus
	}
	return true
}

func getThumbnail(path string, size int32) (uintptr, int32, int32, bool) {
	var f uintptr
	if call(pSHCreateItemFromParsingName, uintptr(unsafe.Pointer(wstr(path))), 0,
		uintptr(unsafe.Pointer(&iidShellItemImageFactory)), uintptr(unsafe.Pointer(&f))) != 0 || f == 0 {
		return 0, 0, 0, false
	}
	var hbm uintptr
	sz := uintptr(uint32(size)) | uintptr(uint32(size))<<32 // SIZE passed by value
	r := comCall(f, 3, sz, 0x0 /*SIIGBF_RESIZETOFIT*/, uintptr(unsafe.Pointer(&hbm)))
	comRelease(f)
	if r != 0 || hbm == 0 {
		return 0, 0, 0, false
	}
	var bm BITMAP
	call(pGetObjectW, hbm, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	alpha := false
	if bm.BmBits != 0 && bm.BmBitsPixel == 32 && bm.BmWidth > 0 && bm.BmHeight != 0 {
		h := bm.BmHeight
		if h < 0 {
			h = -h
		}
		px := unsafe.Slice((*byte)(unsafe.Pointer(bm.BmBits)), int(bm.BmWidthBytes)*int(h))
		for i := 3; i < len(px); i += 4 {
			if px[i] != 0 {
				alpha = true
				break
			}
		}
	}
	h := bm.BmHeight
	if h < 0 {
		h = -h
	}
	return hbm, bm.BmWidth, h, alpha
}

var binaryExts = map[string]bool{".exe": true, ".dll": true, ".sys": true, ".zip": true, ".rar": true, ".7z": true,
	".iso": true, ".msi": true, ".bin": true, ".dat": true, ".db": true, ".jpg": true, ".jpeg": true, ".png": true,
	".gif": true, ".bmp": true, ".webp": true, ".mp3": true, ".mp4": true, ".mkv": true, ".avi": true, ".mov": true,
	".wav": true, ".pdf": true, ".docx": true, ".xlsx": true, ".pptx": true, ".ico": true, ".ttf": true, ".otf": true}

// readText returns the start of a text file, or ok=false if it looks binary.
func readText(path string) (string, bool) {
	if binaryExts[strings.ToLower(filepath.Ext(path))] {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	buf := make([]byte, 256*1024)
	n, _ := f.Read(buf)
	b := buf[:n]
	if n >= 2 && b[0] == 0xFF && b[1] == 0xFE { // UTF-16 LE
		u := make([]uint16, (n-2)/2)
		for i := range u {
			u[i] = uint16(b[2+2*i]) | uint16(b[3+2*i])<<8
		}
		return string(utf16.Decode(u)), true
	}
	if n >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}
	probe := b
	if len(probe) > 8192 {
		probe = probe[:8192]
	}
	for _, c := range probe {
		if c == 0 {
			return "", false
		}
	}
	if utf8.Valid(b) || (len(b) > 4 && utf8.Valid(b[:len(b)-4])) {
		return strings.ToValidUTF8(string(b), ""), true
	}
	// legacy code page (e.g. Windows-1256 Arabic)
	if len(b) == 0 {
		return "", true
	}
	m := call(pMultiByteToWideChar, 0, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0)
	if m == 0 {
		return "", false
	}
	u := make([]uint16, m)
	call(pMultiByteToWideChar, 0, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&u[0])), m)
	return string(utf16.Decode(u)), true
}

// previewShow previews one entry of the result list.
func previewShow(path string, isDir bool) {
	if path == prevPath {
		return
	}
	previewClear()
	if path == "" {
		return
	}
	prevPath = path
	prevName = filepath.Base(path)
	if prevName == "." || prevName == `\` || prevName == "" {
		prevName = path
	}
	fi := statPath(path)
	if fi.ok {
		if !isDir {
			prevLine1 = formatSize(fi.size, 0)
		} else {
			prevLine1 = "مجلد"
		}
		prevLine2 = "تاريخ التعديل: " + formatTime(fi.mtime)
	}
	defer call(pInvalidateRect, hPreview, 0, 1)
	if !isDir && fi.ok {
		if c := handlerFor(filepath.Ext(path)); c != "" && tryHandler(c, path) {
			return
		}
		if fi.size < 512<<20 {
			if txt, ok := readText(path); ok {
				txt = strings.ReplaceAll(strings.ReplaceAll(txt, "\r\n", "\n"), "\n", "\r\n")
				call(pSetWindowTextW, hPrevText, uintptr(unsafe.Pointer(wstr(txt))))
				layoutPreviewChildren()
				call(pShowWindow, hPrevText, SW_SHOW)
				return
			}
		}
	}
	size := previewArea()
	s := size.Right - size.Left
	if h := size.Bottom - size.Top; h > s {
		s = h
	}
	if s < scale(256) {
		s = scale(256)
	}
	if s > 1024 {
		s = 1024
	}
	if hbm, w, h, a := getThumbnail(path, s); hbm != 0 {
		prevBitmap, prevBmpW, prevBmpH, prevBmpAlpha = hbm, w, h, a
		return
	}
	prevMsg = "لا تتوفر معاينة لهذا الملف"
}

func layoutPreviewChildren() {
	rc := previewArea()
	if prevHandler != 0 {
		comCall(prevHandler, 4, uintptr(unsafe.Pointer(&rc))) // SetRect
	}
	call(pMoveWindow, hPrevText, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top), 1)
}

func drawText(hdc uintptr, s string, rc RECT, flags uintptr) {
	if s == "" {
		return
	}
	call(pDrawTextW, hdc, uintptr(unsafe.Pointer(wstr(s))), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), flags)
}

func previewPaint(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc := call(pBeginPaint, hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc RECT
	call(pGetClientRect, hwnd, uintptr(unsafe.Pointer(&rc)))
	call(pFillRect, hdc, uintptr(unsafe.Pointer(&rc)), call(pGetSysColorBrush, 5))
	area := previewArea()
	if prevBitmap != 0 && prevBmpW > 0 && prevBmpH > 0 {
		m := scale(8)
		aw, ah := area.Right-area.Left-2*m, area.Bottom-area.Top-2*m
		if aw > 0 && ah > 0 {
			w, h := prevBmpW, prevBmpH
			if w > aw || h > ah { // scale down to fit
				if int64(w)*int64(ah) > int64(h)*int64(aw) {
					h = int32(int64(h) * int64(aw) / int64(w))
					w = aw
				} else {
					w = int32(int64(w) * int64(ah) / int64(h))
					h = ah
				}
			}
			x := area.Left + m + (aw-w)/2
			y := area.Top + m + (ah-h)/2
			mdc := call(pCreateCompatibleDC, hdc)
			old := call(pSelectObject, mdc, prevBitmap)
			if prevBmpAlpha {
				call(pAlphaBlend, hdc, uintptr(x), uintptr(y), uintptr(w), uintptr(h), mdc, 0, 0,
					uintptr(prevBmpW), uintptr(prevBmpH), 0x01FF0000)
			} else {
				call(pSetStretchBltMode, hdc, 4) // HALFTONE
				call(pStretchBlt, hdc, uintptr(x), uintptr(y), uintptr(w), uintptr(h), mdc, 0, 0,
					uintptr(prevBmpW), uintptr(prevBmpH), 0x00CC0020)
			}
			call(pSelectObject, mdc, old)
			call(pDeleteDC, mdc)
		}
	}
	call(pSetBkModeP, hdc, 1)
	call(pSetTextColor, hdc, call(pGetSysColor, 8))
	oldFont := call(pSelectObject, hdc, hFontUI)
	const dtCenter, dtVCenter, dtSingle, dtNoPrefix, dtEndEllipsis, dtPathEllipsis = 0x1, 0x4, 0x20, 0x800, 0x8000, 0x4000
	if prevPath == "" {
		drawText(hdc, "حدد ملفاً لمعاينته", area, dtCenter|dtVCenter|dtSingle|dtNoPrefix)
	} else if prevMsg != "" {
		drawText(hdc, prevMsg, area, dtCenter|dtVCenter|dtSingle|dtNoPrefix)
	}
	lh := scale(18)
	top := rc.Bottom - infoHeight() + scale(4)
	for _, s := range []string{prevName, prevLine1, prevLine2} {
		r := RECT{rc.Left + scale(6), top, rc.Right - scale(6), top + lh}
		drawText(hdc, s, r, dtCenter|dtSingle|dtNoPrefix|dtEndEllipsis)
		top += lh
	}
	call(pSelectObject, hdc, oldFont)
	call(pEndPaint, hwnd, uintptr(unsafe.Pointer(&ps)))
}

func previewProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case 0x000F: // WM_PAINT
		previewPaint(hwnd)
		return 0
	case 0x0014: // WM_ERASEBKGND
		return 1
	case WM_SIZE:
		layoutPreviewChildren()
		call(pInvalidateRect, hwnd, 0, 1)
		return 0
	case WM_CTLCOLORSTATIC:
		return call(pGetSysColorBrush, 5)
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}

// updatePreview previews the focused/selected result.
func updatePreview() {
	if !settings.ShowPreview || hPreview == 0 {
		return
	}
	if previewBusy { // a preview handler is still loading; try again shortly
		call(pSetTimer, hMain, timerPreview, 150, 0)
		return
	}
	previewBusy = true
	defer func() { previewBusy = false }()
	r := int(int32(sendMsg(hList, LVM_GETNEXTITEM, ^uintptr(0), LVNI_FOCUSED|LVNI_SELECTED)))
	if r < 0 {
		if rows := selectedRows(true); len(rows) > 0 {
			r = rows[0]
		}
	}
	if r < 0 || r >= len(results) || resultsIdx == nil {
		previewClear()
		return
	}
	_, _, fl := resultsIdx.Entry(results[r])
	previewShow(resultsIdx.FullPath(results[r]), fl&fDir != 0)
}

// splitter between the list and the preview pane
func splitterHit() bool {
	if !settings.ShowPreview {
		return false
	}
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	call(pScreenToClient, hMain, uintptr(unsafe.Pointer(&pt)))
	var lr, pr RECT
	call(pGetWindowRect, hList, uintptr(unsafe.Pointer(&lr)))
	call(pGetWindowRect, hPreview, uintptr(unsafe.Pointer(&pr)))
	a := POINT{lr.Right, lr.Top}
	b := POINT{pr.Left, pr.Bottom}
	call(pScreenToClient, hMain, uintptr(unsafe.Pointer(&a)))
	call(pScreenToClient, hMain, uintptr(unsafe.Pointer(&b)))
	return pt.X >= a.X-2 && pt.X <= b.X+2 && pt.Y >= a.Y && pt.Y <= b.Y
}

var previewBusy bool
