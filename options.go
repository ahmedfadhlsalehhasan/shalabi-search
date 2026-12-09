//go:build windows && !installer

package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const optClass = "ShalabiSearchOptions"

const (
	BS_AUTOCHECKBOX     = 0x3
	BS_RIGHTBUTTON      = 0x20
	BS_RIGHT            = 0x200
	BS_DEFPUSHBUTTON    = 0x1
	SS_RIGHT            = 0x2
	ES_MULTILINE        = 0x4
	ES_AUTOVSCROLL      = 0x40
	ES_WANTRETURN       = 0x1000
	WS_VSCROLL          = 0x00200000
	WS_CLIPSIBLINGS     = 0x04000000
	WS_EX_RTLREADING    = 0x2000
	WS_EX_RIGHT         = 0x1000
	BM_GETCHECK         = 0xF0
	BM_SETCHECK         = 0xF1
	TCM_INSERTITEMW     = 0x1300 + 62
	TCM_GETCURSEL       = 0x1300 + 11
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_EX_DLGMODALFRAME = 0x1
	WS_POPUP            = 0x80000000

	idOK      = 1
	idCancel  = 2
	idTabs    = 6000
	idReindex = 6001
)

var (
	hOpt          uintptr
	hOptTab       uintptr
	optWork       *Settings
	optCtls       []optCtl
	optBools      []optBool
	optCombos     []optCombo
	optEdits      []optEdit
	optDrives     []optDrive
	optY          []int32
	optW          int32
	optRegistered bool
)

type optCtl struct {
	h   uintptr
	tab int
}
type optBool struct {
	h uintptr
	p *bool
}
type optCombo struct {
	h   uintptr
	set func(int)
}
type optEdit struct {
	h   uintptr
	set func(string)
}
type optDrive struct {
	h      uintptr
	letter string
}

var pSetBkMode = gdi32.NewProc("SetBkMode")

var rescanValues = []int{0, 15, 60, 360, 1440}
var rescanNames = []string{"أبداً (يدوياً بـ F5)", "كل 15 دقيقة", "كل ساعة", "كل 6 ساعات", "يومياً"}

func registerOptionsClass() {
	if optRegistered {
		return
	}
	wc := WNDCLASSEXW{
		LpfnWndProc:   syscall.NewCallback(optProc),
		HInstance:     hInst,
		HIcon:         hIcon,
		HIconSm:       hIconSm,
		HCursor:       call(pLoadCursorW, 0, 32512),
		HbrBackground: 6, // COLOR_WINDOW+1
		LpszClassName: wstr(optClass),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	optRegistered = true
}

func optCreate(class string, text string, style, exStyle uintptr, x, y, w, h int32, id int) uintptr {
	hw := call(pCreateWindowExW, exStyle, uintptr(unsafe.Pointer(wstr(class))), uintptr(unsafe.Pointer(wstr(text))),
		WS_CHILD|WS_VISIBLE|style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), hOpt, uintptr(id), hInst, 0)
	sendMsg(hw, WM_SETFONT, hFontUI, 1)
	return hw
}

func addCtl(tab int, h uintptr) {
	optCtls = append(optCtls, optCtl{h, tab})
	if tab != 0 {
		call(pShowWindow, h, SW_HIDE)
	}
}

func oCheck(tab int, text string, p *bool) {
	m := scale(24)
	h := optCreate("BUTTON", text, BS_AUTOCHECKBOX|BS_RIGHTBUTTON|BS_RIGHT|WS_TABSTOP, WS_EX_RTLREADING,
		m, optY[tab], optW-2*m, scale(22), 0)
	if *p {
		sendMsg(h, BM_SETCHECK, 1, 0)
	}
	optBools = append(optBools, optBool{h, p})
	addCtl(tab, h)
	optY[tab] += scale(25)
}

func oLabel(tab int, text string) {
	m := scale(24)
	h := optCreate("STATIC", text, SS_RIGHT, WS_EX_RTLREADING, m, optY[tab]+scale(3), optW-2*m, scale(20), 0)
	addCtl(tab, h)
	optY[tab] += scale(24)
}

func oCombo(tab int, label string, items []string, sel int, set func(int)) {
	m := scale(24)
	cw := scale(200)
	lh := optCreate("STATIC", label, SS_RIGHT, WS_EX_RTLREADING, m+cw+scale(10), optY[tab]+scale(4), optW-2*m-cw-scale(10), scale(20), 0)
	addCtl(tab, lh)
	h := optCreate("COMBOBOX", "", 0x3|WS_VSCROLL|WS_TABSTOP, WS_EX_RTLREADING, m, optY[tab], cw, scale(250), 0)
	for _, it := range items {
		sendMsg(h, CB_ADDSTRING, 0, uintptr(unsafe.Pointer(wstr(it))))
	}
	sendMsg(h, CB_SETCURSEL, uintptr(sel), 0)
	optCombos = append(optCombos, optCombo{h, set})
	addCtl(tab, h)
	optY[tab] += scale(32)
}

func oEdit(tab int, label, text string, lines int32, set func(string)) {
	oLabel(tab, label)
	m := scale(24)
	style := uintptr(WS_TABSTOP | ES_AUTOHSCROLL)
	hgt := scale(24)
	if lines > 1 {
		style |= ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN | WS_VSCROLL
		hgt = scale(18)*lines + scale(8)
	}
	h := optCreate("EDIT", text, style, WS_EX_CLIENTEDGE, m, optY[tab], optW-2*m, hgt, 0)
	optEdits = append(optEdits, optEdit{h, set})
	addCtl(tab, h)
	optY[tab] += hgt + scale(10)
}

func openOptions() {
	if hOpt != 0 {
		call(pSetForegroundWindow, hOpt)
		return
	}
	optWork = settings.clone()
	optCtls, optBools, optCombos, optEdits, optDrives = nil, nil, nil, nil, nil
	optW = scale(620)
	hgt := scale(600)
	var rc RECT
	call(pGetWindowRect, hMain, uintptr(unsafe.Pointer(&rc)))
	x := rc.Left + (rc.Right-rc.Left-optW)/2
	y := rc.Top + (rc.Bottom-rc.Top-hgt)/2
	if y < 0 {
		y = 0
	}
	hOpt = call(pCreateWindowExW, WS_EX_DLGMODALFRAME, uintptr(unsafe.Pointer(wstr(optClass))),
		uintptr(unsafe.Pointer(wstr("الخيارات - شلبي سيرش"))), WS_POPUP|WS_CAPTION|WS_SYSMENU|WS_CLIPCHILDREN,
		uintptr(uint32(x)), uintptr(uint32(y)), uintptr(optW), uintptr(hgt), hMain, 0, hInst, 0)
	if hOpt == 0 {
		return
	}
	var crc RECT
	call(pGetClientRect, hOpt, uintptr(unsafe.Pointer(&crc)))
	optW = crc.Right
	ch := crc.Bottom
	m := scale(10)
	hOptTab = optCreate("SysTabControl32", "", WS_CLIPSIBLINGS|WS_TABSTOP, 0, m, m, optW-2*m, ch-scale(62), idTabs)
	tabs := []string{"عام", "البحث", "النتائج", "الفهارس", "الاستثناءات"}
	for i, t := range tabs {
		item := TCITEMW{Mask: 1, PszText: wstr(t)}
		sendMsg(hOptTab, TCM_INSERTITEMW, uintptr(i), uintptr(unsafe.Pointer(&item)))
	}
	optY = make([]int32, len(tabs))
	for i := range optY {
		optY[i] = m + scale(42)
	}
	s := optWork

	// General
	if !isPackaged() {
		oCheck(0, "تشغيل كمسؤول (فهرسة فورية وتحديث لحظي، يُطبَّق عند إعادة التشغيل)", &s.RunAsAdmin)
	}
	if isPackaged() {
		oLabel(0, "للتشغيل مع ويندوز: إدارة المهام ← تطبيقات بدء التشغيل ← شلبي سيرش")
	} else {
		oCheck(0, "تشغيل شلبي سيرش تلقائياً عند بدء ويندوز", &s.StartWithWindows)
	}
	oCheck(0, "إظهار أيقونة في منطقة الإشعارات (بجانب الساعة)", &s.TrayIcon)
	oCheck(0, "إغلاق النافذة إلى منطقة الإشعارات بدلاً من الخروج", &s.CloseToTray)
	oCheck(0, "التصغير إلى منطقة الإشعارات", &s.MinimizeToTray)
	oCheck(0, "فتح البرنامج بنقرة واحدة على أيقونة الإشعارات", &s.SingleClickTray)
	if !isPackaged() {
		oCheck(0, "إضافة \"البحث بشلبي سيرش\" إلى قائمة المجلدات في مستكشف الملفات", &s.ExplorerMenu)
	}
	oCheck(0, "حفظ الفهرس على القرص (تشغيل أسرع)", &s.SaveDB)
	oCheck(0, "التركيز على مربع البحث عند تنشيط النافذة", &s.FocusOnActivate)
	oCheck(0, "إخفاء النافذة بعد فتح نتيجة", &s.CloseAfterOpen)
	optY[0] += scale(8)
	var hkNames []string
	for _, h := range hotkeyDefs {
		hkNames = append(hkNames, h.name)
	}
	oCombo(0, "اختصار عام لإظهار/إخفاء النافذة:", hkNames, s.Hotkey, func(v int) { s.Hotkey = v })

	// Search
	oCheck(1, "البحث أثناء الكتابة (وإلا اضغط Enter للبحث)", &s.SearchAsYouType)
	oCheck(1, "مطابقة حالة الأحرف (A ≠ a)", &s.MatchCase)
	oCheck(1, "مطابقة الكلمة كاملة", &s.WholeWord)
	oCheck(1, "مطابقة المسار الكامل بدلاً من الاسم فقط", &s.MatchPath)
	oCheck(1, "مطابقة التشكيل والعلامات (ـَ ـُ ـِ é ü)", &s.MatchDiacritics)
	oCheck(1, "توحيد الحروف العربية (أ إ آ = ا، ة = ه، ى = ي)", &s.NormArabic)
	oCheck(1, "تفعيل التعبيرات النمطية (Regex)", &s.Regex)
	oCheck(1, "تحديد نص البحث بالكامل عند النقر عليه", &s.SelectOnClick)
	oCheck(1, "حفظ سجل البحث", &s.HistoryEnabled)

	// Results
	oCheck(2, "إخفاء النتائج عندما يكون مربع البحث فارغاً", &s.HideEmpty)
	oCheck(2, "إلغاء التحديد عند كل بحث جديد", &s.ClearSelection)
	oCheck(2, "النقر المزدوج على عمود المسار يفتح المجلد", &s.DblClickPath)
	oCheck(2, "تحديد الصف كاملاً", &s.FullRowSelect)
	oCheck(2, "إظهار خطوط الشبكة", &s.GridLines)
	oCheck(2, "تلوين الصفوف بالتناوب", &s.AltRows)
	oCheck(2, "إظهار تلميح للنص الطويل", &s.Tooltips)
	oCheck(2, "وضع المسار بين علامتي تنصيص عند النسخ", &s.QuotePaths)
	oCheck(2, "إظهار حجم العناصر المحددة في شريط الحالة", &s.SelectionSize)
	oCheck(2, "تسجيل عدد مرات فتح الملفات (عمود مرات الفتح)", &s.RunHistory)
	optY[2] += scale(8)
	oCombo(2, "صيغة الحجم:", []string{"تلقائي (KB, MB, GB)", "كيلوبايت (KB)", "بايت"}, s.SizeFormat, func(v int) { s.SizeFormat = v })

	// Indexes
	oLabel(3, "الأقراص المشمولة في الفهرس:")
	excluded := map[string]bool{}
	for _, d := range s.ExcludedDrives {
		excluded[strings.ToUpper(d)] = true
	}
	drives := listDrives()
	colW := (optW - 2*scale(24)) / 3
	for k, d := range drives {
		fs := volumeFS(d + `\`)
		label := d
		if fs != "" {
			label += "  (" + fs + ")"
		} else {
			label += "  (غير متاح)"
		}
		col := int32(k % 3)
		row := int32(k / 3)
		xx := optW - scale(24) - (col+1)*colW
		h := optCreate("BUTTON", label, BS_AUTOCHECKBOX|BS_RIGHTBUTTON|BS_RIGHT|WS_TABSTOP, WS_EX_RTLREADING,
			xx, optY[3]+row*scale(25), colW-scale(8), scale(22), 0)
		if !excluded[d] {
			sendMsg(h, BM_SETCHECK, 1, 0)
		}
		optDrives = append(optDrives, optDrive{h, d})
		addCtl(3, h)
	}
	optY[3] += int32((len(drives)+2)/3)*scale(25) + scale(6)
	oCheck(3, "مراقبة التغييرات لحظياً على أقراص NTFS (USN Journal)", &s.Monitor)
	oEdit(3, "مجلدات إضافية للفهرسة، مجلد في كل سطر (مثل \\\\server\\share):", strings.Join(s.ExtraFolders, "\r\n"), 4,
		func(v string) { s.ExtraFolders = splitLines(v) })
	oCombo(3, "إعادة فحص المجلدات الإضافية:", rescanNames, indexOf(rescanValues, s.RescanMinutes), func(v int) { s.RescanMinutes = rescanValues[v] })
	bh := optCreate("BUTTON", "إعادة الفهرسة الآن", WS_TABSTOP, 0, scale(24), optY[3], scale(170), scale(28), idReindex)
	addCtl(3, bh)
	if !isAdmin {
		optY[3] += scale(36)
		oLabel(3, "ملاحظة: البرنامج يعمل بدون صلاحيات مسؤول، لذلك الفهرسة أبطأ والتحديث التلقائي غير متاح.")
	}

	// Exclusions
	oCheck(4, "استثناء الملفات والمجلدات المخفية", &s.ExcludeHidden)
	oCheck(4, "استثناء ملفات ومجلدات النظام", &s.ExcludeSystem)
	optY[4] += scale(6)
	oEdit(4, "استثناء المجلدات، مجلد في كل سطر (مثل C:\\Windows\\WinSxS):", strings.Join(s.ExcludeFolders, "\r\n"), 7,
		func(v string) { s.ExcludeFolders = splitLines(v) })
	oEdit(4, "استثناء الملفات (أنماط مفصولة بـ ; مثل: *.tmp;*.log;~$*):", s.ExcludeFiles, 1,
		func(v string) { s.ExcludeFiles = strings.TrimSpace(v) })
	oLabel(4, "تُطبَّق تغييرات الفهارس والاستثناءات بإعادة الفهرسة تلقائياً عند الضغط على موافق.")

	// buttons
	bw, bhgt := scale(100), scale(30)
	ok := optCreate("BUTTON", "موافق", BS_DEFPUSHBUTTON|WS_TABSTOP, 0, optW-m-bw, ch-scale(44), bw, bhgt, idOK)
	cancel := optCreate("BUTTON", "إلغاء", WS_TABSTOP, 0, optW-m-2*bw-scale(8), ch-scale(44), bw, bhgt, idCancel)
	_, _ = ok, cancel

	call(pEnableWindow, hMain, 0)
	call(pShowWindow, hOpt, SW_SHOW)
	call(pSetFocus, ok)
}

func indexOf(a []int, v int) int {
	for i, x := range a {
		if x == v {
			return i
		}
	}
	return 0
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func getText(h uintptr) string {
	n := call(pGetWindowTextLengthW, h)
	buf := make([]uint16, n+1)
	call(pGetWindowTextW, h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func showTab(t int) {
	for _, c := range optCtls {
		showCtl(c.h, c.tab == t)
	}
}

func collectOptions() {
	for _, b := range optBools {
		*b.p = sendMsg(b.h, BM_GETCHECK, 0, 0) == 1
	}
	for _, c := range optCombos {
		if v := int(int32(sendMsg(c.h, CB_GETCURSEL, 0, 0))); v >= 0 {
			c.set(v)
		}
	}
	for _, e := range optEdits {
		e.set(getText(e.h))
	}
	present := map[string]bool{}
	var excl []string
	for _, d := range optDrives {
		present[d.letter] = true
		if sendMsg(d.h, BM_GETCHECK, 0, 0) != 1 {
			excl = append(excl, d.letter)
		}
	}
	for _, d := range optWork.ExcludedDrives {
		if !present[strings.ToUpper(d)] {
			excl = append(excl, d) // keep drives that are not connected now
		}
	}
	optWork.ExcludedDrives = excl
}

func closeOptions(apply bool) {
	if hOpt == 0 {
		return
	}
	if apply {
		collectOptions()
		applySettings(optWork)
	}
	call(pEnableWindow, hMain, 1)
	h := hOpt
	hOpt = 0
	call(pDestroyWindow, h)
	call(pSetForegroundWindow, hMain)
	call(pSetFocus, hEdit)
}

func applySettings(n *Settings) bool {
	old := settings
	// keep things changed elsewhere while the dialog was open
	n.History, n.Bookmarks, n.Runs = old.History, old.Bookmarks, old.Runs
	n.Columns, n.ColWidths, n.SortCol, n.SortDesc, n.Filter = old.Columns, old.ColWidths, old.SortCol, old.SortDesc, old.Filter
	n.FontSize, n.ShowFilter, n.ShowStatus, n.AlwaysOnTop = old.FontSize, old.ShowFilter, old.ShowStatus, old.AlwaysOnTop
	reindex := old.indexKey() != n.indexKey()
	settings = n
	if !isPackaged() && (old.StartWithWindows != n.StartWithWindows || (n.StartWithWindows && old.RunAsAdmin != n.RunAsAdmin)) {
		on := n.StartWithWindows
		go func() {
			if err := setStartup(on); err != nil {
				noteText = "تعذّر ضبط التشغيل مع ويندوز"
				call(pPostMessageW, hMain, msgNote, 0, 0)
			}
		}()
	}
	if !isPackaged() && old.ExplorerMenu != n.ExplorerMenu {
		setExplorerMenu(n.ExplorerMenu)
	}
	if !n.SaveDB {
		os.Remove(dbPath())
	}
	if !n.HistoryEnabled {
		n.History = nil
	}
	if !n.RunHistory {
		n.Runs = map[string]int{}
	}
	noteText = ""
	applyUISettings()
	buildMenu()
	n.save()
	if reindex {
		startIndexing(false)
	}
	infoCache = map[int32]fileInfo{}
	runSearch(true)
	return reindex
}

func optProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case WM_COMMAND:
		switch wp & 0xFFFF {
		case idOK:
			closeOptions(true)
			return 0
		case idCancel:
			closeOptions(false)
			return 0
		case idReindex:
			collectOptions()
			if !applySettings(optWork.clone()) {
				startIndexing(false)
			}
			return 0
		}
	case WM_NOTIFY:
		hdr := (*NMHDR)(unsafe.Pointer(lp))
		if hdr.HwndFrom == hOptTab && hdr.Code == TCN_SELCHANGE {
			showTab(int(sendMsg(hOptTab, TCM_GETCURSEL, 0, 0)))
		}
		return 0
	case WM_CTLCOLORSTATIC:
		call(pSetBkMode, wp, 1)           // TRANSPARENT
		return call(pGetSysColorBrush, 5) // COLOR_WINDOW
	case WM_CLOSE:
		closeOptions(false)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}
