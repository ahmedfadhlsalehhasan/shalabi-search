//go:build windows && !installer

package main

// Search menu helpers in the spirit of Everything's search functions:
// pick a date (or a date range), a drive, a size or a folder, and the
// matching syntax (dm:, c:, size:, under:) is put into the search box.

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

const (
	cmdDate0      = 1600 // + index into dateMenu
	cmdDatePick   = 1650
	cmdDateClear  = 1651
	cmdDriveAll   = 1699
	cmdDrive0     = 1700 // + index into menuDrives
	cmdSize0      = 1750 // + index into sizeMenu
	cmdSizeClear  = 1760
	cmdFolderPick = 1770
	cmdFolderClr  = 1771
	cmdSyntax     = 1772

	dateClass = "ShalabiSearchDate"
	idDateFld = 6100
	idDateFrm = 6101
	idDateTo  = 6102

	DTM_GETSYSTEMTIME = 0x1001
	DTS_SHOWNONE      = 0x2
	DTS_LONGDATEFMT   = 0x4
	GDT_VALID         = 0
	CBS_DROPDOWNLIST  = 0x3

	BIF_RETURNONLYFSDIRS = 0x1
	BIF_NEWDIALOGSTYLE   = 0x40
)

var (
	pSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")

	hDate                    uintptr
	hDateFld, hDateFrm, hDTo uintptr
	dateRegistered           bool
	menuDrives               []string
)

type SYSTEMTIME struct {
	Year, Month, DayOfWeek, Day, Hour, Minute, Second, Milliseconds uint16
}

type BROWSEINFOW struct {
	HwndOwner      uintptr
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

var dateMenu = []struct{ label, value string }{
	{"اليوم", "today"},
	{"أمس", "yesterday"},
	{"هذا الأسبوع", "thisweek"},
	{"الأسبوع الماضي", "lastweek"},
	{"هذا الشهر", "thismonth"},
	{"الشهر الماضي", "lastmonth"},
	{"هذه السنة", "thisyear"},
	{"آخر 7 أيام", "last7days"},
	{"آخر 30 يوماً", "last30days"},
}

var sizeMenu = []struct{ label, value string }{
	{"فارغ (0 بايت)", "empty"},
	{"صغير جداً (حتى 10 ك.ب)", "tiny"},
	{"صغير (10 - 100 ك.ب)", "small"},
	{"متوسط (100 ك.ب - 1 م.ب)", "medium"},
	{"كبير (1 - 16 م.ب)", "large"},
	{"ضخم (16 - 128 م.ب)", "huge"},
	{"عملاق (أكبر من 128 م.ب)", "gigantic"},
}

// rawTokens splits like tokenize but keeps quotes, so text can be rebuilt.
func rawTokens(q string) []string {
	var toks []string
	var cur strings.Builder
	inQ := false
	for _, r := range q {
		if r == '"' {
			inQ = !inQ
		}
		if (r == ' ' || r == '\t') && !inQ {
			if cur.Len() > 0 {
				toks = append(toks, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		toks = append(toks, cur.String())
	}
	return toks
}

func isDateTok(t string) bool {
	k, _, ok := strings.Cut(strings.ToLower(strings.TrimPrefix(t, "!")), ":")
	_, isDate := dateFields[k]
	return ok && isDate
}

func isSizeTok(t string) bool {
	l := strings.ToLower(strings.TrimPrefix(t, "!"))
	return strings.HasPrefix(l, "size:") || strings.HasPrefix(l, "حجم:")
}

func isDriveTok(t string) bool {
	for _, a := range strings.Split(strings.TrimPrefix(t, "!"), "|") {
		if _, ok := isDriveToken(a); !ok {
			return false
		}
	}
	return t != ""
}

func isFolderTok(t string) bool {
	l := strings.ToLower(strings.TrimPrefix(t, "!"))
	for _, p := range []string{"under:", "داخل:", "parent:", "infolder:", "مجلد:"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

// setSearchToken removes the tokens matching drop and, if tok is not empty,
// appends tok; then runs the search.
func setSearchToken(drop func(string) bool, tok string) {
	var keep []string
	for _, t := range rawTokens(getEditText()) {
		if !drop(t) {
			keep = append(keep, t)
		}
	}
	if tok != "" {
		keep = append(keep, tok)
	}
	text := strings.Join(keep, " ")
	if text != "" {
		text += " "
	}
	call(pSetWindowTextW, hEdit, uintptr(unsafe.Pointer(wstr(text))))
	sendMsg(hEdit, EM_SETSEL, ^uintptr(0), ^uintptr(0))
	call(pSetFocus, hEdit)
	runSearch(false)
}

// currentDrives lists the drive letters in the index (C:, D:, ...).
func currentDrives() []string {
	idx := current.Load()
	if idx == nil {
		return nil
	}
	var out []string
	for _, v := range idx.vols {
		if len(v.Letter) == 2 && v.Letter[1] == ':' {
			out = append(out, strings.ToUpper(v.Letter))
		}
	}
	return out
}

// addSearchMenus appends the date, size, drive and folder sub menus.
func addSearchMenus(mSearch uintptr) {
	mDate := call(pCreatePopupMenu)
	for i, d := range dateMenu {
		appendMenu(mDate, MF_STRING, uintptr(cmdDate0+i), d.label)
	}
	appendMenu(mDate, MF_SEPARATOR, 0, "")
	appendMenu(mDate, MF_STRING, cmdDatePick, "تاريخ أو فترة محددة...")
	appendMenu(mDate, MF_STRING, cmdDateClear, "إزالة شرط التاريخ")
	appendMenu(mSearch, MF_POPUP, mDate, "تاريخ التعديل")

	mSize := call(pCreatePopupMenu)
	for i, s := range sizeMenu {
		appendMenu(mSize, MF_STRING, uintptr(cmdSize0+i), s.label)
	}
	appendMenu(mSize, MF_SEPARATOR, 0, "")
	appendMenu(mSize, MF_STRING, cmdSizeClear, "إزالة شرط الحجم")
	appendMenu(mSearch, MF_POPUP, mSize, "الحجم")

	mDrive := call(pCreatePopupMenu)
	appendMenu(mDrive, MF_STRING, cmdDriveAll, "كل الأقراص")
	menuDrives = currentDrives()
	if len(menuDrives) > 0 {
		appendMenu(mDrive, MF_SEPARATOR, 0, "")
	}
	for i, d := range menuDrives {
		appendMenu(mDrive, MF_STRING, uintptr(cmdDrive0+i), "القرص "+d)
	}
	appendMenu(mSearch, MF_POPUP, mDrive, "القرص")

	mFolder := call(pCreatePopupMenu)
	appendMenu(mFolder, MF_STRING, cmdFolderPick, "البحث داخل مجلد...")
	appendMenu(mFolder, MF_STRING, cmdFolderClr, "إزالة شرط المجلد")
	appendMenu(mSearch, MF_POPUP, mFolder, "المجلد")
}

// searchToolCommand handles the commands above; returns false if id is not one of them.
func searchToolCommand(id int) bool {
	switch {
	case id >= cmdDate0 && id < cmdDate0+len(dateMenu):
		setSearchToken(isDateTok, "dm:"+dateMenu[id-cmdDate0].value)
	case id == cmdDatePick:
		openDatePicker()
	case id == cmdDateClear:
		setSearchToken(isDateTok, "")
	case id >= cmdSize0 && id < cmdSize0+len(sizeMenu):
		setSearchToken(isSizeTok, "size:"+sizeMenu[id-cmdSize0].value)
	case id == cmdSizeClear:
		setSearchToken(isSizeTok, "")
	case id == cmdDriveAll:
		setSearchToken(isDriveTok, "")
	case id >= cmdDrive0 && id < cmdDrive0+len(menuDrives):
		setSearchToken(isDriveTok, strings.ToLower(menuDrives[id-cmdDrive0]))
	case id == cmdFolderPick:
		if p := browseFolder("اختر المجلد الذي تريد البحث داخله"); p != "" {
			tok := "under:" + p
			if strings.ContainsAny(p, " \t") {
				tok = `under:"` + p + `"`
			}
			setSearchToken(isFolderTok, tok)
		}
	case id == cmdFolderClr:
		setSearchToken(isFolderTok, "")
	case id == cmdSyntax:
		messageBox(syntaxText, "رموز البحث")
	default:
		return false
	}
	return true
}

func browseFolder(title string) string {
	buf := make([]uint16, 260)
	bi := BROWSEINFOW{HwndOwner: hMain, PszDisplayName: &buf[0], LpszTitle: wstr(title),
		UlFlags: BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE}
	pidl := call(pSHBrowseForFolderW, uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer call(pCoTaskMemFree, pidl)
	path := make([]uint16, 1024)
	if call(pSHGetPathFromIDListW, pidl, uintptr(unsafe.Pointer(&path[0]))) == 0 {
		return ""
	}
	return syscall.UTF16ToString(path)
}

// ---------------- date range dialog ----------------

func dateCtl(class, text string, style, ex uintptr, x, y, w, h int32, id int) uintptr {
	hw := call(pCreateWindowExW, ex, uintptr(unsafe.Pointer(wstr(class))), uintptr(unsafe.Pointer(wstr(text))),
		WS_CHILD|WS_VISIBLE|style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), hDate, uintptr(id), hInst, 0)
	sendMsg(hw, WM_SETFONT, hFontUI, 1)
	return hw
}

func openDatePicker() {
	if hDate != 0 {
		call(pSetForegroundWindow, hDate)
		return
	}
	if !dateRegistered {
		wc := WNDCLASSEXW{
			LpfnWndProc:   syscall.NewCallback(dateProc),
			HInstance:     hInst,
			HIcon:         hIcon,
			HIconSm:       hIconSm,
			HCursor:       call(pLoadCursorW, 0, 32512),
			HbrBackground: 6,
			LpszClassName: wstr(dateClass),
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
		dateRegistered = true
	}
	w, h := scale(420), scale(250)
	var rc RECT
	call(pGetWindowRect, hMain, uintptr(unsafe.Pointer(&rc)))
	x := rc.Left + (rc.Right-rc.Left-w)/2
	y := rc.Top + (rc.Bottom-rc.Top-h)/3
	hDate = call(pCreateWindowExW, WS_EX_DLGMODALFRAME|WS_EX_RTLREADING|0x00400000, // WS_EX_LAYOUTRTL
		uintptr(unsafe.Pointer(wstr(dateClass))), uintptr(unsafe.Pointer(wstr("البحث بتاريخ محدد"))),
		WS_POPUP|WS_CAPTION|WS_SYSMENU, uintptr(uint32(x)), uintptr(uint32(y)), uintptr(w), uintptr(h), hMain, 0, hInst, 0)
	if hDate == 0 {
		return
	}
	var crc RECT
	call(pGetClientRect, hDate, uintptr(unsafe.Pointer(&crc)))
	cw := crc.Right
	m, lw := scale(16), scale(110)
	row := func(i int32) int32 { return m + i*scale(38) }
	dateCtl("STATIC", "نوع التاريخ:", 0, 0, m, row(0)+scale(4), lw, scale(22), 0)
	hDateFld = dateCtl("COMBOBOX", "", CBS_DROPDOWNLIST|WS_TABSTOP|WS_VSCROLL, 0, m+lw, row(0), cw-2*m-lw, scale(200), idDateFld)
	for _, s := range []string{"تاريخ التعديل", "تاريخ الإنشاء", "تاريخ آخر وصول"} {
		sendMsg(hDateFld, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(wstr(s))))
	}
	sendMsg(hDateFld, CB_SETCURSEL, 0, 0)
	dateCtl("STATIC", "من:", 0, 0, m, row(1)+scale(4), lw, scale(22), 0)
	hDateFrm = dateCtl("SysDateTimePick32", "", DTS_SHOWNONE|DTS_LONGDATEFMT|WS_TABSTOP, 0, m+lw, row(1), cw-2*m-lw, scale(26), idDateFrm)
	dateCtl("STATIC", "إلى:", 0, 0, m, row(2)+scale(4), lw, scale(22), 0)
	hDTo = dateCtl("SysDateTimePick32", "", DTS_SHOWNONE|DTS_LONGDATEFMT|WS_TABSTOP, 0, m+lw, row(2), cw-2*m-lw, scale(26), idDateTo)
	dateCtl("STATIC", "ألغِ تحديد \"من\" أو \"إلى\" للبحث قبل أو بعد تاريخ.", 0, 0, m, row(3), cw-2*m, scale(22), 0)
	bw, bh := scale(100), scale(30)
	ok := dateCtl("BUTTON", "بحث", BS_DEFPUSHBUTTON|WS_TABSTOP, 0, m, crc.Bottom-bh-scale(12), bw, bh, idOK)
	dateCtl("BUTTON", "إلغاء", WS_TABSTOP, 0, m+bw+scale(8), crc.Bottom-bh-scale(12), bw, bh, idCancel)
	call(pEnableWindow, hMain, 0)
	call(pShowWindow, hDate, SW_SHOW)
	call(pSetFocus, ok)
}

func dtpDate(h uintptr) (string, bool) {
	var st SYSTEMTIME
	if sendMsg(h, DTM_GETSYSTEMTIME, 0, uintptr(unsafe.Pointer(&st))) != GDT_VALID {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02d", st.Year, st.Month, st.Day), true
}

func closeDatePicker(apply bool) {
	if hDate == 0 {
		return
	}
	tok := ""
	if apply {
		field := []string{"dm", "dc", "da"}[clampInt(int(sendMsg(hDateFld, CB_GETCURSEL, 0, 0)), 0, 2)]
		from, okF := dtpDate(hDateFrm)
		to, okT := dtpDate(hDTo)
		switch {
		case okF && okT && from == to:
			tok = field + ":" + from
		case okF && okT:
			if from > to {
				from, to = to, from
			}
			tok = field + ":" + from + ".." + to
		case okF:
			tok = field + ":>=" + from
		case okT:
			tok = field + ":<=" + to
		}
	}
	call(pEnableWindow, hMain, 1)
	h := hDate
	hDate = 0
	call(pDestroyWindow, h)
	call(pSetForegroundWindow, hMain)
	if tok != "" {
		setSearchToken(isDateTok, tok)
	} else {
		call(pSetFocus, hEdit)
	}
}

func dateProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case WM_COMMAND:
		switch wp & 0xFFFF {
		case idOK:
			closeDatePicker(true)
			return 0
		case idCancel:
			closeDatePicker(false)
			return 0
		}
	case WM_CTLCOLORSTATIC:
		call(pSetBkMode, wp, 1)
		return call(pGetSysColorBrush, 5)
	case WM_CLOSE:
		closeDatePicker(false)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}

const syntaxText = `رموز البحث (مثل Everything):

التاريخ  (dm: التعديل، dc: الإنشاء، da: آخر وصول)
  dm:today   dm:yesterday   dm:thisweek   dm:thismonth   dm:thisyear
  dm:اليوم   dm:أمس   dm:الأسبوع   dm:الشهر   dm:السنة
  dm:2026   dm:2026-12   dm:2026-12-09   dm:9/12/2026
  dm:>2026-01-01   dm:<=2025   dm:2026-01-01..2026-03-31
  dm:last7days   dm:past2weeks   dm:last3months

الحجم
  size:>10mb   size:<500kb   size:1mb..5mb
  size:empty  tiny  small  medium  large  huge  gigantic

الأقراص والمجلدات
  c:              نتائج القرص C فقط
  c:|d:           القرص C أو D
  !c:             استبعاد القرص C
  under:c:\users\ahmed      داخل مجلد وكل ما تحته
  parent:c:\users\ahmed     داخل المجلد مباشرة فقط
  path:مشاريع     الكلمة في أي مكان من المسار

الاسم
  startwith:تقرير   endwith:نهائي   ext:pdf;docx
  file:   folder:   !كلمة   "عبارة كاملة"   *.jpg   regex:

اجمع أكثر من شرط بمسافة:
  تقرير ext:pdf dm:thismonth d:
  *.mp4 size:>1gb under:d:\videos

أو اختر من قائمة بحث ← تاريخ التعديل / الحجم / القرص / المجلد.`
