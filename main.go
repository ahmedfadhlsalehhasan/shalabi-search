//go:build windows && !installer

package main

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

const appTitle = "شلبي سيرش - Shalabi Search"

// appVersion is set at build time: -ldflags "-X main.appVersion=..."
var appVersion = "dev"

const mainClass = "ShalabiSearchWnd"

const (
	idEdit   = 100
	idList   = 101
	idStat   = 102
	idFilter = 103

	cmdReindex       = 1001
	cmdExit          = 1002
	cmdHelp          = 1003
	cmdAbout         = 1004
	cmdAdmin         = 1005
	cmdOptions       = 1006
	cmdBookmarkAdd   = 1007
	cmdBookmarkClear = 1008
	cmdHistoryClear  = 1009
	cmdExport        = 1010
	cmdSelectAll     = 1011
	cmdShow          = 1020

	cmdCase       = 1100
	cmdWord       = 1101
	cmdPath       = 1102
	cmdDiac       = 1103
	cmdNorm       = 1104
	cmdRegex      = 1105
	cmdShowFilter = 1110
	cmdShowStatus = 1111
	cmdGrid       = 1112
	cmdAlt        = 1113
	cmdTop        = 1114
	cmdSortAsc    = 1115
	cmdSortDesc   = 1116
	cmdPreview    = 1117

	cmdFilter0 = 1200
	cmdCol0    = 1300
	cmdSort0   = 1400
	cmdFont0   = 1500
	cmdHist0   = 3000
	cmdBook0   = 4000

	cmdOpen     = 2001
	cmdOpenLoc  = 2002
	cmdCopyPath = 2003
	cmdCopyName = 2004
	cmdProps    = 2005
	cmdCopyDir  = 2006
	cmdRunAs    = 2007
	cmdOpenWith = 2008
	cmdDelete   = 2009

	msgResults = WM_APP + 1
	msgChanged = WM_APP + 2
	msgIndexed = WM_APP + 3
	msgLoaded  = WM_APP + 4
	msgFocus   = WM_APP + 5
	msgNote    = WM_APP + 6
	msgTray    = WM_APP + 10

	timerProgress = 1
	timerRefresh  = 2
	timerSel      = 3
	timerRescan   = 4
	timerPreview  = 5

	WM_ACTIVATE        = 0x0006
	WM_COPYDATA        = 0x004A
	WM_HOTKEY          = 0x0312
	WM_CTLCOLORSTATIC  = 0x0138
	WM_LBUTTONUP       = 0x0202
	WM_LBUTTONDBLCLK   = 0x0203
	WM_RBUTTONUP       = 0x0205
	EN_SETFOCUS        = 0x0100
	CBN_SELCHANGE      = 1
	CB_ADDSTRING       = 0x0143
	CB_SETCURSEL       = 0x014E
	CB_GETCURSEL       = 0x0147
	MF_CHECKED         = 0x8
	MFT_RADIOCHECK     = 0x200
	LVM_DELETECOLUMN   = LVM_FIRST + 28
	LVM_GETCOLUMNWIDTH = LVM_FIRST + 29
	LVS_EX_GRIDLINES   = 0x1
	SW_HIDE            = 0
	SW_RESTORE         = 9
	SW_MAXIMIZE        = 3
)

type colDef struct {
	title string
	width int32
	right bool
}

var colDefs = [colCount]colDef{
	colName:     {"الاسم", 280, false},
	colPath:     {"المسار", 380, false},
	colSize:     {"الحجم", 100, true},
	colExt:      {"الامتداد", 70, false},
	colType:     {"النوع", 150, false},
	colModified: {"تاريخ التعديل", 140, false},
	colCreated:  {"تاريخ الإنشاء", 140, false},
	colAccessed: {"تاريخ آخر وصول", 140, false},
	colAttrs:    {"السمات", 70, false},
	colRuns:     {"مرات الفتح", 80, true},
}

var fontPts = []int32{9, 10, 12, 14}
var fontNames = []string{"صغير", "متوسط", "كبير", "كبير جداً"}

var (
	hInst, hMain, hEdit, hList, hStatus, hFilter uintptr
	hFont, hFontUI                               uintptr
	hIcon, hIconSm                               uintptr
	dpi                                          int32 = 96
	settings                                     *Settings
	visibleCols                                  []int
	trayAdded                                    bool
	hotkeyOn                                     bool
	msgTaskbarCreated                            uint32

	current        atomic.Pointer[Index]
	searchGen      atomic.Int64
	indexing       atomic.Bool
	reindexPending bool
	isAdmin        bool
	startedAt      = time.Now()

	results    []int32
	resultsIdx *Index
	resultNote string

	pendMu  sync.Mutex
	pending struct {
		gen     int64
		res     SearchResult
		idx     *Index
		keepPos bool
		took    time.Duration
	}
	lastSearchTook time.Duration
	selText        string
	noteText       string

	infoCache       = map[int32]fileInfo{}
	iconCache       = map[string]int32{}
	typeCache       = map[string]string{}
	dirIcon   int32 = -1
	driveIcon int32 = -1
)

func init() { runtime.LockOSThread() }

func scale(v int32) int32 { return v * dpi / 96 }

func main() {
	var pathArg string
	startup, noElevate := false, false
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		switch strings.ToLower(args[i]) {
		case "-path", "/path", "--path":
			if i+1 < len(args) {
				pathArg = args[i+1]
				i++
			}
		case "-startup", "--startup":
			startup = true
		case "-noelevate":
			noElevate = true
		case "-install-options":
			installOptions(args[i+1:])
			return
		case "-uninstall-options":
			uninstallOptions()
			return
		}
	}

	// single instance: hand over to the running window
	if h := call(pFindWindowW, uintptr(unsafe.Pointer(wstr(mainClass))), 0); h != 0 {
		u := utf16.Encode([]rune(pathArg + "\x00"))
		cds := COPYDATASTRUCT{DwData: 1, CbData: uint32(len(u) * 2), LpData: uintptr(unsafe.Pointer(&u[0]))}
		sendMsg(h, WM_COPYDATA, 0, uintptr(unsafe.Pointer(&cds)))
		return
	}

	settings = loadSettings()
	isAdmin = call(pIsUserAnAdmin) != 0
	if settings.RunAsAdmin && !isAdmin && !noElevate && !isPackaged() {
		// the Store build has no allowElevation capability, so it never relaunches elevated
		// same as Everything's "Run as administrator" option
		exe, _ := os.Executable()
		params := "-noelevate"
		if startup {
			params += " -startup"
		}
		if pathArg != "" {
			params += ` -path "` + pathArg + `"`
		}
		if call(pShellExecuteW, 0, uintptr(unsafe.Pointer(wstr("runas"))), uintptr(unsafe.Pointer(wstr(exe))),
			uintptr(unsafe.Pointer(wstr(params))), 0, SW_SHOWNORMAL) > 32 {
			return
		}
	}
	call(pSetProcessDPIAware)
	call(pCoInitializeEx, 0, 2)
	icc := INITCOMMONCONTROLSEX{DwSize: 8, DwICC: 0x1 | 0x4 | 0x8 | 0x100 | 0x4000}
	call(pInitCommonControlsEx, uintptr(unsafe.Pointer(&icc)))
	hdc := call(pGetDC, 0)
	dpi = int32(call(pGetDeviceCaps, hdc, 90))
	call(pReleaseDC, 0, hdc)
	if dpi <= 0 {
		dpi = 96
	}
	hInst = call(pGetModuleHandleW, 0)
	hIcon = call(pLoadImageW, hInst, 1, 1, uintptr(scale(32)), uintptr(scale(32)), 0)
	hIconSm = call(pLoadImageW, hInst, 1, 1, uintptr(scale(16)), uintptr(scale(16)), 0)
	if hIcon == 0 {
		hIcon = makeIcon(int(scale(32)))
	}
	if hIconSm == 0 {
		hIconSm = makeIcon(int(scale(16)))
	}
	hFontUI = makeFont(10)
	hFont = makeFont(fontPts[clampInt(settings.FontSize, 0, len(fontPts)-1)])
	msgTaskbarCreated = uint32(call(pRegisterWindowMessageW, uintptr(unsafe.Pointer(wstr("TaskbarCreated")))))

	className := wstr(mainClass)
	wc := WNDCLASSEXW{
		LpfnWndProc:   syscall.NewCallback(wndProc),
		HInstance:     hInst,
		HIcon:         hIcon,
		HIconSm:       hIconSm,
		HCursor:       call(pLoadCursorW, 0, 32512),
		HbrBackground: 16,
		LpszClassName: className,
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	registerOptionsClass()
	registerPreviewClass()

	x, y := int32(-0x80000000), int32(-0x80000000) // CW_USEDEFAULT
	w, h := scale(1000), scale(640)
	if settings.WinW > 200 && settings.WinH > 150 && onScreen(settings.WinX, settings.WinY, settings.WinW, settings.WinH) {
		x, y, w, h = settings.WinX, settings.WinY, settings.WinW, settings.WinH
	}
	hMain = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(wstr(appTitle))),
		WS_OVERLAPPEDWINDOW|WS_CLIPCHILDREN, uintptr(uint32(x)), uintptr(uint32(y)), uintptr(w), uintptr(h), 0, 0, hInst, 0)
	if hMain == 0 {
		return
	}
	call(pChangeWindowMessageFilterEx, hMain, WM_COPYDATA, 1, 0)
	call(pChangeWindowMessageFilterEx, hMain, uintptr(msgTaskbarCreated), 1, 0)
	applyUISettings()
	if pathArg != "" {
		setSearchForPath(pathArg)
	}
	if !(startup && settings.TrayIcon) {
		if settings.Maximized {
			call(pShowWindow, hMain, SW_MAXIMIZE)
		} else {
			call(pShowWindow, hMain, SW_SHOW)
		}
		call(pUpdateWindow, hMain)
		call(pSetFocus, hEdit)
	}
	startIndexing(settings.SaveDB)

	var m MSG
	for {
		r := int32(call(pGetMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if r <= 0 {
			break
		}
		if hOpt != 0 && (m.Hwnd == hOpt || call(pIsChild, hOpt, m.Hwnd) != 0) {
			if m.Message == WM_KEYDOWN && m.WParam == VK_ESCAPE {
				closeOptions(false)
				continue
			}
			if call(pIsDialogMessageW, hOpt, uintptr(unsafe.Pointer(&m))) != 0 {
				continue
			}
		} else if hDate != 0 && (m.Hwnd == hDate || call(pIsChild, hDate, m.Hwnd) != 0) {
			if m.Message == WM_KEYDOWN && m.WParam == VK_ESCAPE {
				closeDatePicker(false)
				continue
			}
			if call(pIsDialogMessageW, hDate, uintptr(unsafe.Pointer(&m))) != 0 {
				continue
			}
		} else if handleKey(&m) {
			continue
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&m)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&m)))
	}
}

func clampInt(v, a, b int) int {
	if v < a {
		return a
	}
	if v > b {
		return b
	}
	return v
}

func onScreen(x, y, w, h int32) bool {
	vx := int32(call(pGetSystemMetrics, 76))
	vy := int32(call(pGetSystemMetrics, 77))
	vw := int32(call(pGetSystemMetrics, 78))
	vh := int32(call(pGetSystemMetrics, 79))
	return x+w > vx+50 && y > vy-20 && x < vx+vw-50 && y < vy+vh-50
}

func makeFont(pt int32) uintptr {
	h := -(pt * dpi / 72)
	return call(pCreateFontW, uintptr(int64(h)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(wstr("Segoe UI"))))
}

func setSearchForPath(p string) {
	p = strings.TrimRight(strings.TrimSpace(p), `\`) + `\`
	call(pSetWindowTextW, hEdit, uintptr(unsafe.Pointer(wstr(`"`+p+`" `))))
	sendMsg(hEdit, EM_SETSEL, ^uintptr(0), ^uintptr(0))
}

func ctrlDown() bool  { return int16(call(pGetKeyState, VK_CONTROL)) < 0 }
func shiftDown() bool { return int16(call(pGetKeyState, 0x10)) < 0 }

func ourWindow(h uintptr) bool {
	return h == hMain || h == hEdit || h == hList || h == hFilter || h == hStatus
}

func handleKey(m *MSG) bool {
	if !ourWindow(m.Hwnd) {
		return false
	}
	if m.Message == WM_SYSKEYDOWN && m.WParam == 'P' {
		onCommand(cmdPreview)
		return true
	}
	if m.Message == WM_SYSKEYDOWN && m.WParam == VK_RETURN && m.Hwnd == hList {
		showProperties()
		return true
	}
	if m.Message == WM_KEYDOWN {
		if ctrlDown() {
			cmd := 0
			switch m.WParam {
			case 'F':
				call(pSetFocus, hEdit)
				sendMsg(hEdit, EM_SETSEL, 0, ^uintptr(0))
				return true
			case 'I':
				cmd = cmdCase
			case 'B':
				cmd = cmdWord
			case 'U':
				cmd = cmdPath
			case 'M':
				cmd = cmdDiac
			case 'R':
				cmd = cmdRegex
			case 'P':
				cmd = cmdOptions
			case 'D':
				cmd = cmdBookmarkAdd
			case 'S':
				cmd = cmdExport
			case 'T':
				cmd = cmdTop
			case 'Q':
				cmd = cmdExit
			}
			if cmd != 0 {
				onCommand(cmd)
				return true
			}
		}
		if m.WParam == VK_F5 {
			startIndexing(false)
			return true
		}
		if m.Hwnd == hEdit {
			switch m.WParam {
			case VK_DOWN:
				if len(results) > 0 {
					call(pSetFocus, hList)
					if selectedRows(true) == nil {
						selectRow(0)
					}
				}
				return true
			case VK_RETURN:
				settings.addHistory(getEditText())
				if !settings.SearchAsYouType {
					runSearch(false)
					return true
				}
				if len(results) > 0 {
					if selectedRows(true) == nil {
						selectRow(0)
					}
					if ctrlDown() {
						openLocation()
					} else {
						openSelected()
					}
				}
				return true
			case VK_ESCAPE:
				if getEditText() == "" && settings.TrayIcon {
					hideWindow()
				} else {
					call(pSetWindowTextW, hEdit, uintptr(unsafe.Pointer(wstr(""))))
				}
				return true
			}
		}
		if m.Hwnd == hList {
			switch {
			case m.WParam == VK_RETURN:
				if ctrlDown() {
					openLocation()
				} else {
					openSelected()
				}
				return true
			case m.WParam == 'C' && ctrlDown():
				copySelected(0)
				return true
			case m.WParam == 'A' && ctrlDown():
				onCommand(cmdSelectAll)
				return true
			case m.WParam == 0x2E: // VK_DELETE
				deleteSelected()
				return true
			case m.WParam == VK_UP:
				if f := int(sendMsg(hList, LVM_GETNEXTITEM, ^uintptr(0), LVNI_FOCUSED)); f == 0 && !shiftDown() {
					call(pSetFocus, hEdit)
					return true
				}
			case m.WParam == VK_ESCAPE:
				call(pSetFocus, hEdit)
				return true
			}
		}
	}
	if m.Message == WM_CHAR && m.Hwnd == hEdit && (m.WParam == '\r' || m.WParam == 27 || (m.WParam < 32 && ctrlDown() && m.WParam != 1 && m.WParam != 3 && m.WParam != 22 && m.WParam != 24 && m.WParam != 26 && m.WParam != 8)) {
		return true
	}
	if m.Message == WM_CHAR && m.Hwnd == hList {
		if m.WParam >= 32 && !ctrlDown() {
			call(pSetFocus, hEdit)
			sendMsg(hEdit, EM_SETSEL, ^uintptr(0), ^uintptr(0))
			sendMsg(hEdit, WM_CHAR, m.WParam, m.LParam)
		}
		return true
	}
	return false
}

// installOptions is called by the installer: -install-options [-portable] [-run-as-admin=0|1] [-startup=0|1] [-context-menu=0|1]
func installOptions(args []string) {
	val := map[string]bool{}
	for _, a := range args {
		a = strings.ToLower(a)
		if a == "-portable" {
			forcePortable = true
			continue
		}
		if k, v, ok := strings.Cut(a, "="); ok {
			val[k] = v == "1"
		}
	}
	settings = loadSettings()
	if v, ok := val["-run-as-admin"]; ok {
		settings.RunAsAdmin = v
	}
	if v, ok := val["-startup"]; ok {
		settings.StartWithWindows = v
		setStartup(v)
	}
	if v, ok := val["-context-menu"]; ok {
		settings.ExplorerMenu = v
		setExplorerMenu(v)
	}
	settings.save()
}

// uninstallOptions removes everything the program registered in Windows.
func uninstallOptions() {
	settings = loadSettings()
	setStartup(false)
	setExplorerMenu(false)
	if h := call(pFindWindowW, uintptr(unsafe.Pointer(wstr(mainClass))), 0); h != 0 {
		call(pPostMessageW, h, WM_COMMAND, cmdExit, 0)
	}
}

// ---------------- window procedure ----------------

func wndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	if msg == msgTaskbarCreated && msgTaskbarCreated != 0 {
		trayAdded = false
		updateTray()
		return 0
	}
	switch msg {
	case WM_CREATE:
		hMain = hwnd
		createControls(hwnd)
		return 0
	case WM_SIZE:
		if wp == 1 && settings.MinimizeToTray && settings.TrayIcon { // SIZE_MINIMIZED
			call(pShowWindow, hwnd, SW_HIDE)
			return 0
		}
		layout()
		return 0
	case WM_SETFOCUS:
		call(pSetFocus, hEdit)
		return 0
	case WM_ACTIVATE:
		if wp&0xFFFF != 0 && settings.FocusOnActivate {
			call(pPostMessageW, hwnd, msgFocus, 0, 0)
		}
	case msgFocus:
		call(pSetFocus, hEdit)
		return 0
	case WM_CLOSE:
		if settings.CloseToTray && settings.TrayIcon {
			hideWindow()
			return 0
		}
		call(pDestroyWindow, hwnd)
		return 0
	case WM_COMMAND:
		id := wp & 0xFFFF
		code := (wp >> 16) & 0xFFFF
		if id == idEdit {
			if code == EN_CHANGE && settings.SearchAsYouType {
				runSearch(false)
			}
			if code == EN_SETFOCUS && settings.SelectOnClick {
				call(pPostMessageW, hEdit, EM_SETSEL, 0, ^uintptr(0))
			}
			return 0
		}
		if id == idFilter {
			if code == CBN_SELCHANGE {
				settings.Filter = int(sendMsg(hFilter, CB_GETCURSEL, 0, 0))
				buildMenu()
				runSearch(false)
			}
			return 0
		}
		onCommand(int(id))
		return 0
	case WM_NOTIFY:
		return onNotify(lp)
	case WM_TIMER:
		switch wp {
		case timerProgress:
			updateStatus()
		case timerRefresh:
			call(pKillTimer, hwnd, timerRefresh)
			runSearch(true)
		case timerSel:
			call(pKillTimer, hwnd, timerSel)
			updateSelectionInfo()
		case timerRescan:
			startIndexing(false)
		case timerPreview:
			call(pKillTimer, hwnd, timerPreview)
			updatePreview()
		}
		return 0
	case WM_HOTKEY:
		toggleWindow()
		return 0
	case WM_COPYDATA:
		cds := (*COPYDATASTRUCT)(unsafe.Pointer(lp))
		if cds.CbData >= 2 && cds.LpData != 0 {
			u := unsafe.Slice((*uint16)(unsafe.Pointer(cds.LpData)), cds.CbData/2)
			if p := syscall.UTF16ToString(u); p != "" {
				setSearchForPath(p)
			}
		}
		showWindow()
		return 1
	case msgTray:
		switch lp & 0xFFFF {
		case WM_LBUTTONUP:
			if settings.SingleClickTray {
				toggleWindow()
			}
		case WM_LBUTTONDBLCLK:
			if !settings.SingleClickTray {
				showWindow()
			}
		case WM_RBUTTONUP:
			trayMenu()
		}
		return 0
	case msgResults:
		pendMu.Lock()
		p := pending
		pendMu.Unlock()
		if p.gen != searchGen.Load() {
			return 0
		}
		results = p.res.Rows
		resultNote = p.res.Note
		resultsIdx = p.idx
		lastSearchTook = p.took
		if !p.keepPos {
			infoCache = map[int32]fileInfo{}
			if settings.ClearSelection {
				deselectAll()
			}
			sendMsg(hList, LVM_SETITEMCOUNT, uintptr(len(results)), 0)
			if len(results) > 0 {
				sendMsg(hList, LVM_ENSUREVISIBLE, 0, 0)
			}
		} else {
			if len(infoCache) > 50000 {
				infoCache = map[int32]fileInfo{}
			}
			sendMsg(hList, LVM_SETITEMCOUNT, uintptr(len(results)), LVSICF_NOSCROLL)
		}
		call(pInvalidateRect, hList, 0, 0)
		selText = ""
		updateStatus()
		if settings.ShowPreview {
			call(pSetTimer, hwnd, timerPreview, 150, 0)
		}
		return 0
	case msgChanged:
		call(pSetTimer, hwnd, timerRefresh, 400, 0)
		return 0
	case msgLoaded:
		runSearch(false)
		return 0
	case msgIndexed:
		call(pKillTimer, hwnd, timerProgress)
		indexing.Store(false)
		infoCache = map[int32]fileInfo{}
		runSearch(true)
		if reindexPending {
			reindexPending = false
			startIndexing(false)
		}
		return 0
	case msgNote:
		updateStatus()
		return 0
	case 0x0020: // WM_SETCURSOR
		if wp == hwnd && splitterHit() {
			call(pSetCursor, call(pLoadCursorW, 0, 32644)) // IDC_SIZEWE
			return 1
		}
	case 0x0201: // WM_LBUTTONDOWN
		if splitterHit() {
			call(pSetCapture, hwnd)
			splitDragging = true
		}
		return 0
	case 0x0200: // WM_MOUSEMOVE
		if splitDragging {
			var rc RECT
			call(pGetClientRect, hwnd, uintptr(unsafe.Pointer(&rc)))
			x := int32(int16(lp & 0xFFFF))
			settings.PreviewWidth = rc.Right - x - scale(5)/2
			layout()
			call(pSetCursor, call(pLoadCursorW, 0, 32644))
		}
		return 0
	case WM_LBUTTONUP:
		if splitDragging {
			splitDragging = false
			call(pReleaseCapture)
		}
		return 0
	case WM_DESTROY:
		previewClear()
		saveOnExit()
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}

var savedOnExit bool

func saveOnExit() {
	if savedOnExit {
		return
	}
	savedOnExit = true
	if call(pIsIconic, hMain) == 0 {
		settings.Maximized = call(pIsZoomed, hMain) != 0
		if !settings.Maximized {
			var rc RECT
			call(pGetWindowRect, hMain, uintptr(unsafe.Pointer(&rc)))
			settings.WinX, settings.WinY, settings.WinW, settings.WinH = rc.Left, rc.Top, rc.Right-rc.Left, rc.Bottom-rc.Top
		}
	}
	saveColWidths()
	settings.save()
	removeTray()
	if hotkeyOn {
		call(pUnregisterHotKey, hMain, 1)
	}
	idx := current.Load()
	if settings.SaveDB {
		if idx != nil && !idx.Cached {
			idx.SaveDB(dbPath())
		}
	} else {
		os.Remove(dbPath())
	}
	if idx != nil {
		idx.Close()
	}
}

func createControls(hwnd uintptr) {
	hEdit = call(pCreateWindowExW, WS_EX_CLIENTEDGE, uintptr(unsafe.Pointer(wstr("EDIT"))), 0,
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|ES_AUTOHSCROLL, 0, 0, 100, 20, hwnd, idEdit, hInst, 0)
	sendMsg(hEdit, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(wstr("اكتب اسم الملف أو المجلد للبحث..."))))

	hFilter = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(wstr("COMBOBOX"))), 0,
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|0x3|0x00200000, 0, 0, 100, 300, hwnd, idFilter, hInst, 0)
	for _, f := range filterDefs {
		sendMsg(hFilter, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(wstr(f.name))))
	}
	sendMsg(hFilter, CB_SETCURSEL, uintptr(settings.Filter), 0)

	hList = call(pCreateWindowExW, WS_EX_CLIENTEDGE, uintptr(unsafe.Pointer(wstr("SysListView32"))), 0,
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|LVS_REPORT|LVS_SHOWSELALWAYS|LVS_OWNERDATA|LVS_SHAREIMAGELISTS,
		0, 0, 100, 100, hwnd, idList, hInst, 0)
	var sfi SHFILEINFOW
	himl := call(pSHGetFileInfoW, uintptr(unsafe.Pointer(wstr("x"))), FILE_ATTRIBUTE_NORMAL,
		uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), SHGFI_SYSICONINDEX|SHGFI_SMALLICON|SHGFI_USEFILEATTRIBUTES)
	if himl != 0 {
		sendMsg(hList, LVM_SETIMAGELIST, LVSIL_SMALL, himl)
	}

	hStatus = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(wstr("msctls_statusbar32"))), 0,
		WS_CHILD|WS_VISIBLE|0x0100, 0, 0, 0, 0, hwnd, idStat, hInst, 0)

	createPreviewPane(hwnd)
	setFonts()
	rebuildColumns(false)
	buildMenu()
}

func setFonts() {
	sendMsg(hEdit, WM_SETFONT, hFont, 1)
	sendMsg(hFilter, WM_SETFONT, hFont, 1)
	sendMsg(hList, WM_SETFONT, hFont, 1)
	sendMsg(hStatus, WM_SETFONT, hFontUI, 1)
}

// applyUISettings applies settings that affect the main window.
func applyUISettings() {
	ex := uintptr(LVS_EX_DOUBLEBUFFER)
	if settings.FullRowSelect {
		ex |= LVS_EX_FULLROWSELECT
	}
	if settings.GridLines {
		ex |= LVS_EX_GRIDLINES
	}
	if settings.Tooltips {
		ex |= LVS_EX_LABELTIP
	}
	mask := uintptr(LVS_EX_DOUBLEBUFFER | LVS_EX_FULLROWSELECT | LVS_EX_GRIDLINES | LVS_EX_LABELTIP)
	sendMsg(hList, LVM_SETEXTENDEDLISTVIEWSTYLE, mask, ex)
	top := ^uintptr(1) // HWND_NOTOPMOST (-2)
	if settings.AlwaysOnTop {
		top = ^uintptr(0) // HWND_TOPMOST (-1)
	}
	call(pSetWindowPos, hMain, top, 0, 0, 0, 0, 0x1|0x2|0x10)
	showCtl(hFilter, settings.ShowFilter)
	showCtl(hStatus, settings.ShowStatus)
	showCtl(hPreview, settings.ShowPreview)
	updateTray()
	registerHotkey()
	call(pKillTimer, hMain, timerRescan)
	if settings.RescanMinutes > 0 && len(settings.ExtraFolders) > 0 {
		call(pSetTimer, hMain, timerRescan, uintptr(settings.RescanMinutes)*60000, 0)
	}
	layout()
	call(pInvalidateRect, hList, 0, 1)
}

func showCtl(h uintptr, on bool) {
	if on {
		call(pShowWindow, h, SW_SHOW)
	} else {
		call(pShowWindow, h, SW_HIDE)
	}
}

func registerHotkey() {
	if hotkeyOn {
		call(pUnregisterHotKey, hMain, 1)
		hotkeyOn = false
	}
	if settings.Hotkey > 0 {
		hk := hotkeyDefs[settings.Hotkey]
		hotkeyOn = call(pRegisterHotKey, hMain, 1, hk.mod|0x4000 /*MOD_NOREPEAT*/, hk.vk) != 0
		if !hotkeyOn {
			noteText = "تعذّر تسجيل الاختصار " + hk.name + " (قد يكون مستخدماً من برنامج آخر)"
		}
	}
}

func appendMenu(m uintptr, flags uintptr, id uintptr, text string) {
	call(pAppendMenuW, m, flags, id, uintptr(unsafe.Pointer(wstr(text))))
}

func chk(b bool) uintptr {
	if b {
		return MF_CHECKED
	}
	return 0
}

var hMenuBar uintptr

func buildMenu() {
	menu := call(pCreateMenu)

	mFile := call(pCreatePopupMenu)
	appendMenu(mFile, MF_STRING, cmdExport, "تصدير النتائج...\tCtrl+S")
	appendMenu(mFile, MF_STRING, cmdReindex, "إعادة الفهرسة\tF5")
	if !isAdmin {
		appendMenu(mFile, MF_STRING, cmdAdmin, "إعادة التشغيل كمسؤول (فهرسة أسرع)")
	}
	appendMenu(mFile, MF_SEPARATOR, 0, "")
	appendMenu(mFile, MF_STRING, cmdExit, "خروج\tCtrl+Q")

	mEdit := call(pCreatePopupMenu)
	appendMenu(mEdit, MF_STRING, cmdOpen, "فتح\tEnter")
	appendMenu(mEdit, MF_STRING, cmdOpenLoc, "فتح موقع الملف\tCtrl+Enter")
	appendMenu(mEdit, MF_SEPARATOR, 0, "")
	appendMenu(mEdit, MF_STRING, cmdCopyPath, "نسخ المسار الكامل\tCtrl+C")
	appendMenu(mEdit, MF_STRING, cmdCopyName, "نسخ الاسم")
	appendMenu(mEdit, MF_STRING, cmdCopyDir, "نسخ مسار المجلد")
	appendMenu(mEdit, MF_SEPARATOR, 0, "")
	appendMenu(mEdit, MF_STRING, cmdSelectAll, "تحديد الكل\tCtrl+A")

	mView := call(pCreatePopupMenu)
	mCols := call(pCreatePopupMenu)
	for c := 0; c < colCount; c++ {
		fl := chk(containsInt(settings.Columns, c))
		if c == colName {
			fl |= MF_GRAYED
		}
		appendMenu(mCols, MF_STRING|fl, uintptr(cmdCol0+c), colDefs[c].title)
	}
	appendMenu(mView, MF_POPUP, mCols, "الأعمدة")
	mSort := call(pCreatePopupMenu)
	for c := 0; c < colCount; c++ {
		appendMenu(mSort, MF_STRING|MFT_RADIOCHECK|chk(settings.SortCol == c), uintptr(cmdSort0+c), colDefs[c].title)
	}
	appendMenu(mSort, MF_SEPARATOR, 0, "")
	appendMenu(mSort, MF_STRING|MFT_RADIOCHECK|chk(!settings.SortDesc), cmdSortAsc, "تصاعدي")
	appendMenu(mSort, MF_STRING|MFT_RADIOCHECK|chk(settings.SortDesc), cmdSortDesc, "تنازلي")
	appendMenu(mView, MF_POPUP, mSort, "ترتيب حسب")
	appendMenu(mView, MF_SEPARATOR, 0, "")
	appendMenu(mView, MF_STRING|chk(settings.ShowFilter), cmdShowFilter, "شريط الفلاتر")
	appendMenu(mView, MF_STRING|chk(settings.ShowStatus), cmdShowStatus, "شريط الحالة")
	appendMenu(mView, MF_STRING|chk(settings.ShowPreview), cmdPreview, "جزء المعاينة\tAlt+P")
	appendMenu(mView, MF_STRING|chk(settings.GridLines), cmdGrid, "خطوط الشبكة")
	appendMenu(mView, MF_STRING|chk(settings.AltRows), cmdAlt, "تلوين الصفوف بالتناوب")
	mFont := call(pCreatePopupMenu)
	for i, n := range fontNames {
		appendMenu(mFont, MF_STRING|MFT_RADIOCHECK|chk(settings.FontSize == i), uintptr(cmdFont0+i), n)
	}
	appendMenu(mView, MF_POPUP, mFont, "حجم الخط")
	appendMenu(mView, MF_SEPARATOR, 0, "")
	appendMenu(mView, MF_STRING|chk(settings.AlwaysOnTop), cmdTop, "دائماً في المقدمة\tCtrl+T")

	mSearch := call(pCreatePopupMenu)
	appendMenu(mSearch, MF_STRING|chk(settings.MatchCase), cmdCase, "مطابقة حالة الأحرف\tCtrl+I")
	appendMenu(mSearch, MF_STRING|chk(settings.WholeWord), cmdWord, "مطابقة الكلمة كاملة\tCtrl+B")
	appendMenu(mSearch, MF_STRING|chk(settings.MatchPath), cmdPath, "مطابقة المسار\tCtrl+U")
	appendMenu(mSearch, MF_STRING|chk(settings.MatchDiacritics), cmdDiac, "مطابقة التشكيل\tCtrl+M")
	appendMenu(mSearch, MF_STRING|chk(settings.NormArabic), cmdNorm, "توحيد الحروف العربية (أ إ آ ا)")
	appendMenu(mSearch, MF_STRING|chk(settings.Regex), cmdRegex, "تفعيل التعبيرات النمطية Regex\tCtrl+R")
	appendMenu(mSearch, MF_SEPARATOR, 0, "")
	for i, f := range filterDefs {
		appendMenu(mSearch, MF_STRING|MFT_RADIOCHECK|chk(settings.Filter == i), uintptr(cmdFilter0+i), f.name)
	}
	appendMenu(mSearch, MF_SEPARATOR, 0, "")
	addSearchMenus(mSearch)
	appendMenu(mSearch, MF_SEPARATOR, 0, "")
	mHist := call(pCreatePopupMenu)
	if len(settings.History) == 0 {
		appendMenu(mHist, MF_STRING|MF_GRAYED, 0, "(فارغ)")
	}
	for i, h := range settings.History {
		appendMenu(mHist, MF_STRING, uintptr(cmdHist0+i), menuText(h))
	}
	appendMenu(mHist, MF_SEPARATOR, 0, "")
	appendMenu(mHist, MF_STRING, cmdHistoryClear, "مسح السجل")
	appendMenu(mSearch, MF_POPUP, mHist, "عمليات البحث الأخيرة")

	mBook := call(pCreatePopupMenu)
	appendMenu(mBook, MF_STRING, cmdBookmarkAdd, "إضافة البحث الحالي إلى المفضلة\tCtrl+D")
	appendMenu(mBook, MF_STRING, cmdBookmarkClear, "حذف كل المفضلة")
	if len(settings.Bookmarks) > 0 {
		appendMenu(mBook, MF_SEPARATOR, 0, "")
	}
	for i, b := range settings.Bookmarks {
		appendMenu(mBook, MF_STRING, uintptr(cmdBook0+i), menuText(b.Name))
	}

	mTools := call(pCreatePopupMenu)
	appendMenu(mTools, MF_STRING, cmdOptions, "الخيارات...\tCtrl+P")

	mHelp := call(pCreatePopupMenu)
	appendMenu(mHelp, MF_STRING, cmdHelp, "طريقة البحث")
	appendMenu(mHelp, MF_STRING, cmdSyntax, "رموز البحث (التاريخ، الحجم، الأقراص، المجلدات)")
	appendMenu(mHelp, MF_STRING, cmdAbout, "حول شلبي سيرش")

	appendMenu(menu, MF_POPUP, mFile, "ملف")
	appendMenu(menu, MF_POPUP, mEdit, "تحرير")
	appendMenu(menu, MF_POPUP, mView, "عرض")
	appendMenu(menu, MF_POPUP, mSearch, "بحث")
	appendMenu(menu, MF_POPUP, mBook, "المفضلة")
	appendMenu(menu, MF_POPUP, mTools, "أدوات")
	appendMenu(menu, MF_POPUP, mHelp, "مساعدة")
	call(pSetMenu, hMain, menu)
	if hMenuBar != 0 {
		call(pDestroyMenu, hMenuBar)
	}
	hMenuBar = menu
	call(pDrawMenuBar, hMain)
}

func menuText(s string) string {
	s = strings.ReplaceAll(s, "&", "&&")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60]) + "…"
	}
	return s
}

func saveColWidths() {
	for k, id := range visibleCols {
		w := int32(sendMsg(hList, LVM_GETCOLUMNWIDTH, uintptr(k), 0))
		if w > 0 {
			settings.ColWidths[id] = w
		}
	}
}

func rebuildColumns(save bool) {
	if save {
		saveColWidths()
	}
	for sendMsg(hList, LVM_DELETECOLUMN, 0, 0) != 0 {
	}
	visibleCols = append([]int(nil), settings.Columns...)
	for k, id := range visibleCols {
		d := colDefs[id]
		w := settings.ColWidths[id]
		if w <= 0 {
			w = scale(d.width)
		}
		f := int32(LVCFMT_LEFT)
		if d.right {
			f = LVCFMT_RIGHT
		}
		col := LVCOLUMNW{Mask: LVCF_TEXT | LVCF_WIDTH | LVCF_SUBITEM | LVCF_FMT, Fmt: f, Cx: w,
			PszText: wstr(d.title), ISubItem: int32(k)}
		sendMsg(hList, LVM_INSERTCOLUMNW, uintptr(k), uintptr(unsafe.Pointer(&col)))
	}
	updateSortArrows()
	call(pInvalidateRect, hList, 0, 1)
}

func updateSortArrows() {
	hdr := sendMsg(hList, LVM_GETHEADER, 0, 0)
	if hdr == 0 {
		return
	}
	for k, id := range visibleCols {
		item := HDITEMW{Mask: HDI_FORMAT}
		sendMsg(hdr, HDM_GETITEMW, uintptr(k), uintptr(unsafe.Pointer(&item)))
		item.Fmt &^= HDF_SORTUP | HDF_SORTDOWN
		if id == settings.SortCol {
			if settings.SortDesc {
				item.Fmt |= HDF_SORTDOWN
			} else {
				item.Fmt |= HDF_SORTUP
			}
		}
		sendMsg(hdr, HDM_SETITEMW, uintptr(k), uintptr(unsafe.Pointer(&item)))
	}
}

func layout() {
	if hList == 0 {
		return
	}
	var rc RECT
	call(pGetClientRect, hMain, uintptr(unsafe.Pointer(&rc)))
	var sh int32
	if settings.ShowStatus {
		sendMsg(hStatus, WM_SIZE, 0, 0)
		var src RECT
		call(pGetWindowRect, hStatus, uintptr(unsafe.Pointer(&src)))
		sh = src.Bottom - src.Top
	}
	m := scale(6)
	eh := fontPts[clampInt(settings.FontSize, 0, 3)]*dpi/72 + scale(12)
	w := rc.Right - rc.Left
	ew := w - 2*m
	if settings.ShowFilter {
		fw := scale(150)
		ew -= fw + m
		call(pMoveWindow, hFilter, uintptr(m+ew+m), uintptr(m), uintptr(fw), uintptr(scale(300)), 1)
	}
	call(pMoveWindow, hEdit, uintptr(m), uintptr(m), uintptr(ew), uintptr(eh), 1)
	top := m + eh + m
	lh := rc.Bottom - top - sh
	if lh < 0 {
		lh = 0
	}
	lw := w
	if settings.ShowPreview && hPreview != 0 {
		split := scale(5)
		pw := settings.PreviewWidth
		if pw <= 0 {
			pw = w * 35 / 100
		}
		if pw > w-scale(250) {
			pw = w - scale(250)
		}
		if pw < scale(150) {
			pw = scale(150)
		}
		lw = w - pw - split
		if lw < 0 {
			lw = 0
		}
		call(pMoveWindow, hPreview, uintptr(lw+split), uintptr(top), uintptr(pw), uintptr(lh), 1)
	}
	call(pMoveWindow, hList, 0, uintptr(top), uintptr(lw), uintptr(lh), 1)
}

// ---------------- tray & window visibility ----------------

func updateTray() {
	if settings.TrayIcon && !trayAdded {
		nid := NOTIFYICONDATAW{HWnd: hMain, UID: 1, UFlags: 0x1 | 0x2 | 0x4, UCallbackMessage: msgTray, HIcon: hIconSm}
		nid.CbSize = uint32(unsafe.Sizeof(nid))
		copy(nid.SzTip[:], utf16.Encode([]rune("شلبي سيرش")))
		trayAdded = call(pShellNotifyIconW, 0, uintptr(unsafe.Pointer(&nid))) != 0
	} else if !settings.TrayIcon {
		removeTray()
	}
}

func removeTray() {
	if !trayAdded {
		return
	}
	nid := NOTIFYICONDATAW{HWnd: hMain, UID: 1}
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	call(pShellNotifyIconW, 2, uintptr(unsafe.Pointer(&nid)))
	trayAdded = false
}

func trayMenu() {
	m := call(pCreatePopupMenu)
	appendMenu(m, MF_STRING, cmdShow, "إظهار شلبي سيرش")
	appendMenu(m, MF_STRING, cmdOptions, "الخيارات...")
	appendMenu(m, MF_STRING, cmdReindex, "إعادة الفهرسة")
	appendMenu(m, MF_SEPARATOR, 0, "")
	appendMenu(m, MF_STRING, cmdExit, "خروج")
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	call(pSetForegroundWindow, hMain)
	cmd := call(pTrackPopupMenu, m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, hMain, 0)
	call(pDestroyMenu, m)
	if cmd != 0 {
		onCommand(int(cmd))
	}
}

func showWindow() {
	if call(pIsIconic, hMain) != 0 {
		call(pShowWindow, hMain, SW_RESTORE)
	} else {
		call(pShowWindow, hMain, SW_SHOW)
	}
	call(pSetForegroundWindow, hMain)
	call(pSetFocus, hEdit)
	sendMsg(hEdit, EM_SETSEL, 0, ^uintptr(0))
}

func hideWindow() {
	if settings.TrayIcon {
		call(pShowWindow, hMain, SW_HIDE)
	} else {
		call(pShowWindow, hMain, 6) // SW_MINIMIZE
	}
}

func toggleWindow() {
	if call(pIsWindowVisible, hMain) != 0 && call(pIsIconic, hMain) == 0 && call(pGetForegroundWindow) == hMain {
		hideWindow()
	} else {
		showWindow()
	}
}

// ---------------- indexing & searching ----------------

func startIndexing(loadCache bool) {
	if indexing.Swap(true) {
		reindexPending = true
		return
	}
	call(pSetTimer, hMain, timerProgress, 250, 0)
	updateStatus()
	opts := settings.indexOptions(isAdmin)
	go func() {
		if loadCache && current.Load() == nil {
			if idx, err := LoadDB(dbPath()); err == nil {
				current.Store(idx)
				call(pPostMessageW, hMain, msgLoaded, 0, 0)
			}
		}
		idx := BuildIndex(opts)
		old := current.Swap(idx)
		if old != nil {
			old.Close()
		}
		idx.StartWatching(func() { call(pPostMessageW, hMain, msgChanged, 0, 0) })
		call(pPostMessageW, hMain, msgIndexed, 0, 0)
	}()
}

func getEditText() string {
	n := call(pGetWindowTextLengthW, hEdit)
	buf := make([]uint16, n+1)
	call(pGetWindowTextW, hEdit, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func runSearch(keepPos bool) {
	idx := current.Load()
	gen := searchGen.Add(1)
	if idx == nil {
		return
	}
	text := getEditText()
	if settings.HideEmpty && strings.TrimSpace(text) == "" && settings.Filter == 0 {
		pendMu.Lock()
		pending.gen, pending.res, pending.idx, pending.keepPos, pending.took = gen, SearchResult{}, idx, false, 0
		pendMu.Unlock()
		call(pPostMessageW, hMain, msgResults, 0, 0)
		return
	}
	o := settings.searchOptions()
	col, desc := settings.SortCol, settings.SortDesc
	var runs map[string]int
	if col == colRuns {
		runs = make(map[string]int, len(settings.Runs))
		for k, v := range settings.Runs {
			runs[k] = v
		}
	}
	go func() {
		t0 := time.Now()
		res, ok := idx.Search(text, o, gen, &searchGen, col, desc, runs)
		if !ok || searchGen.Load() != gen {
			return
		}
		pendMu.Lock()
		pending.gen, pending.res, pending.idx, pending.keepPos = gen, res, idx, keepPos
		pending.took = time.Since(t0)
		pendMu.Unlock()
		call(pPostMessageW, hMain, msgResults, 0, 0)
	}()
}

func updateStatus() {
	if hStatus == 0 {
		return
	}
	var parts []string
	idx := current.Load()
	parts = append(parts, commas(int64(len(results)))+" نتيجة")
	if selText != "" {
		parts = append(parts, selText)
	}
	if indexing.Load() {
		s := "جاري الفهرسة... " + commas(indexProgress.Load())
		if idx != nil && idx.Cached {
			s = "يُعرض الفهرس المحفوظ - " + s
		}
		parts = append(parts, s)
	} else if idx != nil {
		parts = append(parts, "الفهرس: "+commas(int64(idx.Count()))+" عنصر")
		parts = append(parts, fmt.Sprintf("الفهرسة: %.1f ث", idx.Took.Seconds()))
		if lastSearchTook > 0 {
			parts = append(parts, fmt.Sprintf("البحث: %d مللي ث", lastSearchTook.Milliseconds()))
		}
		mft := false
		for _, v := range idx.vols {
			if v.UsesMFT {
				mft = true
			}
		}
		if mft && settings.Monitor {
			parts = append(parts, "تحديث تلقائي")
		} else if !isAdmin {
			parts = append(parts, "وضع محدود (بدون صلاحيات مسؤول)")
		}
	}
	var flags []string
	if settings.MatchCase {
		flags = append(flags, "حالة الأحرف")
	}
	if settings.WholeWord {
		flags = append(flags, "كلمة كاملة")
	}
	if settings.MatchPath {
		flags = append(flags, "المسار")
	}
	if settings.MatchDiacritics {
		flags = append(flags, "التشكيل")
	}
	if settings.Regex {
		flags = append(flags, "Regex")
	}
	if len(flags) > 0 {
		parts = append(parts, "مطابقة: "+strings.Join(flags, "، "))
	}
	if resultNote != "" {
		parts = append(parts, resultNote)
	}
	if noteText != "" {
		parts = append(parts, noteText)
	}
	call(pSetWindowTextW, hStatus, uintptr(unsafe.Pointer(wstr(strings.Join(parts, "   |   ")))))
}

func updateSelectionInfo() {
	rows := selectedRows(false)
	if len(rows) == 0 {
		selText = ""
	} else {
		selText = "محدد: " + commas(int64(len(rows)))
		if settings.SelectionSize && len(rows) <= 5000 && resultsIdx != nil {
			var total int64
			for _, r := range rows {
				if r < len(results) {
					if fi := getInfo(results[r]); fi.ok && fi.attrs&FILE_ATTRIBUTE_DIRECTORY == 0 {
						total += fi.size
					}
				}
			}
			selText += " (" + formatSize(total, 0) + ")"
		}
	}
	updateStatus()
}

func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatSize(n int64, format int) string {
	switch format {
	case 1:
		return commas((n+1023)/1024) + " KB"
	case 2:
		return commas(n)
	}
	f := float64(n)
	switch {
	case n < 1024:
		return strconv.FormatInt(n, 10) + " B"
	case f < 1024*1024:
		return fmt.Sprintf("%.1f KB", f/1024)
	case f < 1024*1024*1024:
		return fmt.Sprintf("%.1f MB", f/1024/1024)
	case f < 1024*1024*1024*1024:
		return fmt.Sprintf("%.2f GB", f/1024/1024/1024)
	}
	return fmt.Sprintf("%.2f TB", f/1024/1024/1024/1024)
}

// ---------------- list view ----------------

func onNotify(lp uintptr) uintptr {
	hdr := (*NMHDR)(unsafe.Pointer(lp))
	if hdr.HwndFrom != hList {
		return 0
	}
	switch hdr.Code {
	case LVN_GETDISPINFOW:
		di := (*NMLVDISPINFOW)(unsafe.Pointer(lp))
		fillItem(&di.Item)
	case LVN_ODFINDITEMW:
		return ^uintptr(0)
	case NM_CUSTOMDRAW:
		cd := (*NMLVCUSTOMDRAW)(unsafe.Pointer(lp))
		switch cd.DrawStage {
		case 1: // CDDS_PREPAINT
			if settings.AltRows {
				return 0x20 // CDRF_NOTIFYITEMDRAW
			}
		case 0x10001: // CDDS_ITEMPREPAINT
			if cd.ItemSpec%2 == 1 {
				cd.ClrTextBk = 0xFAF5F0 // BGR: light blue-grey
				return 0x2              // CDRF_NEWFONT
			}
		}
		return 0
	case LVN_ITEMCHANGED, LVN_ODSTATECHANGED:
		call(pSetTimer, hMain, timerSel, 120, 0)
		if settings.ShowPreview {
			call(pSetTimer, hMain, timerPreview, 150, 0)
		}
	case NM_DBLCLK:
		nm := (*NMLISTVIEW)(unsafe.Pointer(lp))
		if nm.IItem >= 0 {
			if settings.DblClickPath && int(nm.ISubItem) < len(visibleCols) && visibleCols[nm.ISubItem] == colPath {
				openFolderOf(int(nm.IItem))
			} else {
				openSelected()
			}
		}
	case NM_RCLICK:
		nm := (*NMLISTVIEW)(unsafe.Pointer(lp))
		if nm.IItem >= 0 {
			showContextMenu()
		}
	case LVN_COLUMNCLICK:
		nm := (*NMLISTVIEW)(unsafe.Pointer(lp))
		if int(nm.ISubItem) < len(visibleCols) {
			setSort(visibleCols[nm.ISubItem], -1)
		}
	}
	return 0
}

// setSort: dir -1 = toggle/auto, 0 = asc, 1 = desc
func setSort(c int, dir int) {
	if dir < 0 {
		if c == settings.SortCol {
			settings.SortDesc = !settings.SortDesc
		} else {
			settings.SortCol = c
			settings.SortDesc = c == colSize || c == colModified || c == colCreated || c == colAccessed || c == colRuns
		}
	} else {
		settings.SortCol = c
		settings.SortDesc = dir == 1
	}
	updateSortArrows()
	buildMenu()
	runSearch(false)
}

func setItemText(item *LVITEMW, s string) {
	if item.PszText == nil || item.CchTextMax <= 0 {
		return
	}
	buf := unsafe.Slice(item.PszText, item.CchTextMax)
	u := syscall.StringToUTF16(s)
	if len(u) > len(buf) {
		u = u[:len(buf)]
		u[len(u)-1] = 0
	}
	copy(buf, u)
}

func getInfo(i int32) fileInfo {
	if fi, ok := infoCache[i]; ok {
		return fi
	}
	fi := statPath(resultsIdx.FullPath(i))
	infoCache[i] = fi
	return fi
}

func formatTime(t100 int64) string {
	if t100 <= 0 {
		return ""
	}
	t := time.Unix(0, (t100-116444736000000000)*100)
	return t.Local().Format("2006/01/02 15:04")
}

func attrString(a uint32) string {
	var b strings.Builder
	for _, x := range []struct {
		bit uint32
		c   byte
	}{{0x1, 'R'}, {0x2, 'H'}, {0x4, 'S'}, {0x10, 'D'}, {0x20, 'A'}, {0x800, 'C'}, {0x4000, 'E'}} {
		if a&x.bit != 0 {
			b.WriteByte(x.c)
		}
	}
	return b.String()
}

func fillItem(item *LVITEMW) {
	row := int(item.IItem)
	if row < 0 || row >= len(results) || resultsIdx == nil || int(item.ISubItem) >= len(visibleCols) {
		return
	}
	i := results[row]
	name, folder, fl := resultsIdx.Entry(i)
	if item.Mask&LVIF_TEXT != 0 {
		s := ""
		switch visibleCols[item.ISubItem] {
		case colName:
			s = name
		case colPath:
			s = folder
		case colSize:
			if fl&fDir == 0 {
				if fi := getInfo(i); fi.ok {
					s = formatSize(fi.size, settings.SizeFormat)
				}
			}
		case colExt:
			if fl&fDir == 0 {
				s = extOf(name)
			}
		case colType:
			s = typeName(name, fl)
		case colModified:
			if fi := getInfo(i); fi.ok {
				s = formatTime(fi.mtime)
			}
		case colCreated:
			if fi := getInfo(i); fi.ok {
				s = formatTime(fi.ctime)
			}
		case colAccessed:
			if fi := getInfo(i); fi.ok {
				s = formatTime(fi.atime)
			}
		case colAttrs:
			if fi := getInfo(i); fi.ok {
				s = attrString(fi.attrs)
			}
		case colRuns:
			if n := settings.Runs[strings.ToLower(resultsIdx.FullPath(i))]; n > 0 {
				s = strconv.Itoa(n)
			}
		}
		setItemText(item, s)
	}
	if item.Mask&LVIF_IMAGE != 0 && item.ISubItem == 0 {
		item.IImage = iconFor(name, fl)
	}
}

func typeName(name string, fl uint8) string {
	key := "<dir>"
	attr := uintptr(FILE_ATTRIBUTE_DIRECTORY)
	if fl&fVol != 0 {
		return "قرص"
	}
	if fl&fDir == 0 {
		key = strings.ToLower(filepath.Ext(name))
		attr = FILE_ATTRIBUTE_NORMAL
	}
	if t, ok := typeCache[key]; ok {
		return t
	}
	var sfi SHFILEINFOW
	call(pSHGetFileInfoW, uintptr(unsafe.Pointer(wstr("file"+key))), attr,
		uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), 0x400|SHGFI_USEFILEATTRIBUTES) // SHGFI_TYPENAME
	t := syscall.UTF16ToString(sfi.SzTypeName[:])
	typeCache[key] = t
	return t
}

func iconFor(name string, fl uint8) int32 {
	var sfi SHFILEINFOW
	switch {
	case fl&fVol != 0:
		if driveIcon < 0 {
			call(pSHGetFileInfoW, uintptr(unsafe.Pointer(wstr(`C:\`))), 0,
				uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), SHGFI_SYSICONINDEX|SHGFI_SMALLICON)
			driveIcon = sfi.IIcon
		}
		return driveIcon
	case fl&fDir != 0:
		if dirIcon < 0 {
			call(pSHGetFileInfoW, uintptr(unsafe.Pointer(wstr("folder"))), FILE_ATTRIBUTE_DIRECTORY,
				uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), SHGFI_SYSICONINDEX|SHGFI_SMALLICON|SHGFI_USEFILEATTRIBUTES)
			dirIcon = sfi.IIcon
		}
		return dirIcon
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ic, ok := iconCache[ext]; ok {
		return ic
	}
	call(pSHGetFileInfoW, uintptr(unsafe.Pointer(wstr("file"+ext))), FILE_ATTRIBUTE_NORMAL,
		uintptr(unsafe.Pointer(&sfi)), unsafe.Sizeof(sfi), SHGFI_SYSICONINDEX|SHGFI_SMALLICON|SHGFI_USEFILEATTRIBUTES)
	iconCache[ext] = sfi.IIcon
	return sfi.IIcon
}

func selectedRows(first bool) []int {
	var rows []int
	i := ^uintptr(0)
	for {
		r := sendMsg(hList, LVM_GETNEXTITEM, i, LVNI_SELECTED)
		if int32(r) < 0 {
			break
		}
		rows = append(rows, int(int32(r)))
		if first {
			break
		}
		i = r
	}
	return rows
}

func deselectAll() {
	it := LVITEMW{StateMask: LVIS_SELECTED | LVIS_FOCUSED}
	sendMsg(hList, LVM_SETITEMSTATE, ^uintptr(0), uintptr(unsafe.Pointer(&it)))
}

func selectRow(r int) {
	deselectAll()
	it := LVITEMW{State: LVIS_SELECTED | LVIS_FOCUSED, StateMask: LVIS_SELECTED | LVIS_FOCUSED}
	sendMsg(hList, LVM_SETITEMSTATE, uintptr(r), uintptr(unsafe.Pointer(&it)))
	sendMsg(hList, LVM_ENSUREVISIBLE, uintptr(r), 0)
}

func selectedPaths() []string {
	var out []string
	if resultsIdx == nil {
		return nil
	}
	for _, r := range selectedRows(false) {
		if r < len(results) {
			out = append(out, resultsIdx.FullPath(results[r]))
		}
	}
	return out
}

func shellExec(verb, file, params, dir string) bool {
	var v, p, d uintptr
	if verb != "" {
		v = uintptr(unsafe.Pointer(wstr(verb)))
	}
	if params != "" {
		p = uintptr(unsafe.Pointer(wstr(params)))
	}
	if dir != "" {
		d = uintptr(unsafe.Pointer(wstr(dir)))
	}
	return call(pShellExecuteW, hMain, v, uintptr(unsafe.Pointer(wstr(file))), p, d, SW_SHOWNORMAL) > 32
}

func recordRun(p string) {
	if settings.RunHistory {
		settings.Runs[strings.ToLower(p)]++
	}
}

func afterOpen() {
	settings.addHistory(getEditText())
	if settings.CloseAfterOpen {
		hideWindow()
	}
}

func openSelected() {
	ps := selectedPaths()
	if len(ps) > 20 {
		ps = ps[:20]
	}
	for _, p := range ps {
		if shellExec("", p, "", filepath.Dir(p)) {
			recordRun(p)
		}
	}
	if len(ps) > 0 {
		afterOpen()
	}
}

func openLocation() {
	for _, p := range selectedPaths() {
		shellExec("open", "explorer.exe", `/select,"`+p+`"`, "")
		afterOpen()
		break
	}
}

func openFolderOf(row int) {
	if resultsIdx == nil || row >= len(results) {
		return
	}
	_, folder, _ := resultsIdx.Entry(results[row])
	if folder != "" {
		shellExec("open", folder, "", "")
		afterOpen()
	}
}

func shellExecEx(verb string, file string) {
	sei := SHELLEXECUTEINFOW{FMask: 0x0000000C, Hwnd: hMain, LpVerb: wstr(verb), LpFile: wstr(file), NShow: SW_SHOW}
	sei.CbSize = uint32(unsafe.Sizeof(sei))
	call(pShellExecuteExW, uintptr(unsafe.Pointer(&sei)))
}

func showProperties() {
	if ps := selectedPaths(); len(ps) > 0 {
		shellExecEx("properties", ps[0])
	}
}

func deleteSelected() {
	ps := selectedPaths()
	if len(ps) == 0 {
		return
	}
	var u []uint16
	for _, p := range ps {
		u = append(u, utf16.Encode([]rune(p))...)
		u = append(u, 0)
	}
	u = append(u, 0)
	op := SHFILEOPSTRUCTW{Hwnd: hMain, WFunc: 3, PFrom: &u[0], FFlags: 0x40 | 0x4000} // FO_DELETE, FOF_ALLOWUNDO|FOF_WANTNUKEWARNING
	call(pSHFileOperationW, uintptr(unsafe.Pointer(&op)))
}

// mode: 0 full path, 1 name, 2 folder
func copySelected(mode int) {
	ps := selectedPaths()
	if len(ps) == 0 {
		return
	}
	for k := range ps {
		switch mode {
		case 1:
			ps[k] = filepath.Base(ps[k])
		case 2:
			ps[k] = filepath.Dir(ps[k])
		}
		if settings.QuotePaths && mode != 1 {
			ps[k] = `"` + ps[k] + `"`
		}
	}
	setClipboard(strings.Join(ps, "\r\n"))
}

func setClipboard(s string) {
	u := syscall.StringToUTF16(s)
	if call(pOpenClipboard, hMain) == 0 {
		return
	}
	call(pEmptyClipboard)
	h := call(pGlobalAlloc, GMEM_MOVEABLE, uintptr(len(u)*2))
	if h != 0 {
		p := call(pGlobalLock, h)
		if p != 0 {
			dst := unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u))
			copy(dst, u)
			call(pGlobalUnlock, h)
			call(pSetClipboardData, CF_UNICODETEXT, h)
		}
	}
	call(pCloseClipboard)
}

func showContextMenu() {
	m := call(pCreatePopupMenu)
	appendMenu(m, MF_STRING, cmdOpen, "فتح")
	appendMenu(m, MF_STRING, cmdOpenWith, "فتح باستخدام...")
	if !isPackaged() {
		appendMenu(m, MF_STRING, cmdRunAs, "تشغيل كمسؤول")
	}
	appendMenu(m, MF_STRING, cmdOpenLoc, "فتح موقع الملف")
	appendMenu(m, MF_SEPARATOR, 0, "")
	appendMenu(m, MF_STRING, cmdCopyPath, "نسخ المسار الكامل\tCtrl+C")
	appendMenu(m, MF_STRING, cmdCopyName, "نسخ الاسم")
	appendMenu(m, MF_STRING, cmdCopyDir, "نسخ مسار المجلد")
	appendMenu(m, MF_SEPARATOR, 0, "")
	appendMenu(m, MF_STRING, cmdDelete, "حذف (إلى سلة المحذوفات)\tDel")
	appendMenu(m, MF_SEPARATOR, 0, "")
	appendMenu(m, MF_STRING, cmdProps, "خصائص\tAlt+Enter")
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	cmd := call(pTrackPopupMenu, m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, hMain, 0)
	call(pDestroyMenu, m)
	if cmd != 0 {
		onCommand(int(cmd))
	}
}

func messageBox(text, title string) {
	call(pMessageBoxW, hMain, uintptr(unsafe.Pointer(wstr(text))), uintptr(unsafe.Pointer(wstr(title))),
		MB_OK|MB_ICONINFORMATION|MB_RTLREADING|MB_RIGHT)
}

const helpText = `البحث يتم فوراً أثناء الكتابة.

كلمات متعددة:   تقرير 2024   ← يجب أن يحتوي الاسم على الكلمتين
استبعاد:   !مؤقت
عبارة كاملة:   "تقرير مالي"
النجمة وعلامة الاستفهام:   *.pdf   أو   صورة??.jpg
الامتداد:   ext:pdf;docx;xlsx
الملفات فقط:   file:اسم       المجلدات فقط:   folder:اسم
البحث في المسار:   users\desktop   (أي كلمة تحتوي على \ )
تعبير نمطي:   regex:^IMG_\d+\.jpg$   (أو فعّل Regex من قائمة بحث)

التاريخ:   dm:today   dm:thisweek   dm:2026-12-09   dm:2026-01-01..2026-03-31
الحجم:   size:>10mb   size:large
الأقراص والمجلدات:   c:   c:|d:   !c:   under:d:\مشاريع   parent:c:\users
(كل الرموز في: مساعدة ← رموز البحث، أو اختر من قائمة بحث ← تاريخ التعديل / الحجم / القرص / المجلد)

قائمة بحث: مطابقة حالة الأحرف، الكلمة كاملة، المسار، التشكيل، توحيد الحروف العربية، والفلاتر (صوت، صور، فيديو، مستندات...).
المفضلة: احفظ أي بحث مع إعداداته وارجع له بنقرة.

اختصارات:
Enter فتح      Ctrl+Enter فتح الموقع      Alt+Enter خصائص
Ctrl+C نسخ المسار      Del حذف إلى السلة      Ctrl+A تحديد الكل
Ctrl+F البحث      Ctrl+I/B/U/M/R خيارات المطابقة
Ctrl+D إضافة للمفضلة      Ctrl+S تصدير      Ctrl+P الخيارات
Ctrl+T دائماً في المقدمة      Alt+P جزء المعاينة
F5 إعادة الفهرسة      Esc مسح البحث`

func onCommand(id int) {
	if searchToolCommand(id) {
		return
	}
	switch {
	case id >= cmdFilter0 && id < cmdFilter0+len(filterDefs):
		settings.Filter = id - cmdFilter0
		sendMsg(hFilter, CB_SETCURSEL, uintptr(settings.Filter), 0)
		buildMenu()
		runSearch(false)
		return
	case id >= cmdCol0 && id < cmdCol0+colCount:
		c := id - cmdCol0
		if c == colName {
			return
		}
		if containsInt(settings.Columns, c) {
			var n []int
			for _, x := range settings.Columns {
				if x != c {
					n = append(n, x)
				}
			}
			saveColWidths()
			settings.Columns = n
		} else {
			saveColWidths()
			settings.Columns = append(settings.Columns, c)
		}
		rebuildColumns(false)
		buildMenu()
		return
	case id >= cmdSort0 && id < cmdSort0+colCount:
		setSort(id-cmdSort0, -1)
		return
	case id >= cmdFont0 && id < cmdFont0+len(fontPts):
		settings.FontSize = id - cmdFont0
		old := hFont
		hFont = makeFont(fontPts[settings.FontSize])
		setFonts()
		gdi32.NewProc("DeleteObject").Call(old)
		layout()
		buildMenu()
		return
	case id >= cmdHist0 && id < cmdHist0+len(settings.History):
		call(pSetWindowTextW, hEdit, uintptr(unsafe.Pointer(wstr(settings.History[id-cmdHist0]))))
		call(pSetFocus, hEdit)
		sendMsg(hEdit, EM_SETSEL, ^uintptr(0), ^uintptr(0))
		if !settings.SearchAsYouType {
			runSearch(false)
		}
		return
	case id >= cmdBook0 && id < cmdBook0+len(settings.Bookmarks):
		openBookmark(settings.Bookmarks[id-cmdBook0])
		return
	}
	toggle := func(p *bool) {
		*p = !*p
		buildMenu()
		runSearch(false)
		updateStatus()
	}
	switch id {
	case cmdReindex:
		startIndexing(false)
	case cmdExit:
		call(pDestroyWindow, hMain)
	case cmdShow:
		showWindow()
	case cmdOptions:
		showWindow()
		openOptions()
	case cmdHelp:
		messageBox(helpText, "طريقة البحث")
	case cmdAbout:
		messageBox("شلبي سيرش "+appVersion+"\nبحث فوري عن الملفات والمجلدات في جميع الأقراص.\n\nيقرأ جدول الملفات الرئيسي (MFT) مباشرة على أقراص NTFS ويتابع التغييرات لحظياً.", "حول شلبي سيرش")
	case cmdAdmin:
		exe, err := os.Executable()
		if err == nil {
			saveOnExit()
			call(pDestroyWindow, hMain)
			shellExec("runas", exe, "", "")
		}
	case cmdExport:
		exportResults()
	case cmdSelectAll:
		it := LVITEMW{State: LVIS_SELECTED, StateMask: LVIS_SELECTED}
		sendMsg(hList, LVM_SETITEMSTATE, ^uintptr(0), uintptr(unsafe.Pointer(&it)))
	case cmdCase:
		toggle(&settings.MatchCase)
	case cmdWord:
		toggle(&settings.WholeWord)
	case cmdPath:
		toggle(&settings.MatchPath)
	case cmdDiac:
		toggle(&settings.MatchDiacritics)
	case cmdNorm:
		toggle(&settings.NormArabic)
	case cmdRegex:
		toggle(&settings.Regex)
	case cmdShowFilter:
		settings.ShowFilter = !settings.ShowFilter
		applyUISettings()
		buildMenu()
	case cmdPreview:
		settings.ShowPreview = !settings.ShowPreview
		if !settings.ShowPreview {
			previewClear()
		}
		applyUISettings()
		buildMenu()
		updatePreview()
	case cmdShowStatus:
		settings.ShowStatus = !settings.ShowStatus
		applyUISettings()
		buildMenu()
	case cmdGrid:
		settings.GridLines = !settings.GridLines
		applyUISettings()
		buildMenu()
	case cmdAlt:
		settings.AltRows = !settings.AltRows
		applyUISettings()
		buildMenu()
	case cmdTop:
		settings.AlwaysOnTop = !settings.AlwaysOnTop
		applyUISettings()
		buildMenu()
	case cmdSortAsc:
		setSort(settings.SortCol, 0)
	case cmdSortDesc:
		setSort(settings.SortCol, 1)
	case cmdBookmarkAdd:
		q := getEditText()
		name := q
		if strings.TrimSpace(name) == "" {
			name = "(الكل)"
		}
		if settings.Filter > 0 {
			name += "  [" + filterDefs[settings.Filter].name + "]"
		}
		settings.Bookmarks = append(settings.Bookmarks, Bookmark{Name: name, Query: q, Filter: settings.Filter,
			SortCol: settings.SortCol, SortDesc: settings.SortDesc, Opts: settings.searchOptions()})
		settings.save()
		buildMenu()
		noteText = "تمت الإضافة إلى المفضلة: " + name
		updateStatus()
	case cmdBookmarkClear:
		settings.Bookmarks = nil
		buildMenu()
	case cmdHistoryClear:
		settings.History = nil
		buildMenu()
	case cmdOpen:
		openSelected()
	case cmdOpenLoc:
		openLocation()
	case cmdCopyPath:
		copySelected(0)
	case cmdCopyName:
		copySelected(1)
	case cmdCopyDir:
		copySelected(2)
	case cmdProps:
		showProperties()
	case cmdOpenWith:
		if ps := selectedPaths(); len(ps) > 0 {
			shellExecEx("openas", ps[0])
		}
	case cmdRunAs:
		if ps := selectedPaths(); len(ps) > 0 {
			if shellExec("runas", ps[0], "", filepath.Dir(ps[0])) {
				recordRun(ps[0])
			}
		}
	case cmdDelete:
		deleteSelected()
	}
}

func openBookmark(b Bookmark) {
	o := b.Opts
	settings.MatchCase, settings.WholeWord, settings.MatchPath = o.Case, o.WholeWord, o.Path
	settings.MatchDiacritics, settings.NormArabic, settings.Regex = o.Diacritics, o.NormArabic, o.Regex
	settings.Filter = clampInt(b.Filter, 0, len(filterDefs)-1)
	settings.SortCol, settings.SortDesc = clampInt(b.SortCol, 0, colCount-1), b.SortDesc
	sendMsg(hFilter, CB_SETCURSEL, uintptr(settings.Filter), 0)
	updateSortArrows()
	buildMenu()
	call(pSetWindowTextW, hEdit, uintptr(unsafe.Pointer(wstr(b.Query))))
	runSearch(false)
	call(pSetFocus, hEdit)
}

// ---------------- export ----------------

func exportResults() {
	if resultsIdx == nil || len(results) == 0 {
		messageBox("لا توجد نتائج للتصدير.", "تصدير")
		return
	}
	buf := make([]uint16, 1024)
	copy(buf, utf16.Encode([]rune("نتائج البحث.csv")))
	filter := utf16.Encode([]rune("ملف CSV (*.csv)\x00*.csv\x00ملف نصي - المسارات فقط (*.txt)\x00*.txt\x00\x00"))
	ofn := OPENFILENAMEW{HwndOwner: hMain, LpstrFilter: &filter[0], NFilterIndex: 1, LpstrFile: &buf[0],
		NMaxFile: uint32(len(buf)), Flags: 0x2 | 0x800 | 0x4, LpstrDefExt: wstr("csv"), LpstrTitle: wstr("تصدير النتائج")}
	ofn.LStructSize = uint32(unsafe.Sizeof(ofn))
	if call(pGetSaveFileNameW, uintptr(unsafe.Pointer(&ofn))) == 0 {
		return
	}
	path := syscall.UTF16ToString(buf)
	txt := strings.EqualFold(filepath.Ext(path), ".txt")
	rows := append([]int32(nil), results...)
	idx := resultsIdx
	sizeFmt := settings.SizeFormat
	noteText = "جاري التصدير..."
	updateStatus()
	go func() {
		err := writeExport(path, txt, rows, idx, sizeFmt)
		if err != nil {
			noteText = "فشل التصدير: " + err.Error()
		} else {
			noteText = "تم تصدير " + commas(int64(len(rows))) + " نتيجة إلى " + filepath.Base(path)
		}
		call(pPostMessageW, hMain, msgNote, 0, 0)
	}()
}

func csvField(s string) string {
	if strings.ContainsAny(s, ",\"\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

func writeExport(path string, txt bool, rows []int32, idx *Index, sizeFmt int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriterSize(f, 1<<20)
	w.WriteString("\uFEFF")
	withInfo := len(rows) <= 200000
	if !txt {
		if withInfo {
			w.WriteString("الاسم,المسار,الحجم,تاريخ التعديل\r\n")
		} else {
			w.WriteString("الاسم,المسار\r\n")
		}
	}
	for _, i := range rows {
		name, folder, fl := idx.Entry(i)
		if txt {
			w.WriteString(idx.FullPath(i) + "\r\n")
			continue
		}
		w.WriteString(csvField(name) + "," + csvField(folder))
		if withInfo {
			fi := statPath(idx.FullPath(i))
			size := ""
			if fi.ok && fl&fDir == 0 {
				size = strconv.FormatInt(fi.size, 10)
			}
			w.WriteString("," + size + "," + formatTime(fi.mtime))
		}
		w.WriteString("\r\n")
	}
	_ = sizeFmt
	return w.Flush()
}

// ---------------- fallback icon ----------------

func makeIcon(size int) uintptr {
	if size < 16 {
		size = 16
	}
	bmi := BITMAPINFOHEADER{BiWidth: int32(size), BiHeight: -int32(size), BiPlanes: 1, BiBitCount: 32}
	bmi.BiSize = uint32(unsafe.Sizeof(bmi))
	var bits unsafe.Pointer
	hbm := call(pCreateDIBSection, 0, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbm == 0 || bits == nil {
		return 0
	}
	px := unsafe.Slice((*uint32)(bits), size*size)
	s := float64(size)
	cx, cy, r := s*0.40, s*0.40, s*0.28
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			d := math.Hypot(fx-cx, fy-cy)
			if math.Abs(d-r) < s*0.085 || (fx > cx+r*0.6 && fy > cy+r*0.6 && math.Abs((fx-cx)-(fy-cy)) < s*0.1 && fx < s*0.92) {
				px[y*size+x] = 0xFF0D5CAB
			}
		}
	}
	mask := call(pCreateBitmap, uintptr(size), uintptr(size), 1, 1, 0)
	ii := ICONINFO{FIcon: 1, HbmMask: mask, HbmColor: hbm}
	return call(pCreateIconIndirect, uintptr(unsafe.Pointer(&ii)))
}
