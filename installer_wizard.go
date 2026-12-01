//go:build windows && installer

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	pgLicense = iota
	pgDir
	pgOptions
	pgInstall
	pgFinish
	pgUConfirm
	pgUInstall
	pgUFinish
)

var (
	hInst, hWiz, hLang, hFont, hBold, hBig, hIcon, hIconSm uintptr
	dpi                                                    int32 = 96
	page                                                   int
	uninstallMode, silent                                  bool
	working, done                                          bool
	ctls                                                   []wctl
	hTitle, hSub, hHdrBg, hHdrIcon                         uintptr
	hBtnBack, hBtnNext, hBtnCancel                         uintptr
	hDirEdit, hSpaceReq, hSpaceFree                        uintptr
	hProg, hLog, hStatusLbl, hLicense                      uintptr
	hRunAfter, hRemoveData                                 uintptr
	hFinTitle, hFinText                                    uintptr
	chkMap                                                 []chk
	hRadioApp, hRadioDir                                   uintptr
	hLangCombo                                             uintptr
	whiteBrush                                             uintptr
)

type wctl struct {
	h    uintptr
	page int
}

type chk struct {
	h uintptr
	p *bool
}

func init() { runtime.LockOSThread() }

func scale(v int32) int32 { return v * dpi / 96 }

func defaultDir() string {
	pf := os.Getenv("ProgramW6432")
	if pf == "" {
		pf = os.Getenv("ProgramFiles")
	}
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "Shalabi Search")
}

func main() {
	self, _ := os.Executable()
	args := os.Args[1:]
	run := false
	for _, a := range args {
		la := strings.ToLower(a)
		switch {
		case la == "/uninstall":
			uninstallMode = true
		case la == "/s":
			silent = true
		case la == "/_run":
			run = true
		case strings.HasPrefix(la, "/dir="):
			opts.Dir = a[5:]
		}
	}
	if strings.EqualFold(filepath.Base(self), "Uninstall.exe") {
		uninstallMode = true
	}
	prev := readPrevious()
	if uninstallMode && !run {
		// run a temporary copy so the program folder can be deleted
		dir := filepath.Dir(self)
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("ShalabiUninstall-%d.exe", os.Getpid()))
		if b, err := os.ReadFile(self); err == nil && os.WriteFile(tmp, b, 0755) == nil {
			a := []string{"/uninstall", "/_run", "/dir=" + dir}
			if silent {
				a = append(a, "/S")
			}
			if exec.Command(tmp, a...).Start() == nil {
				return
			}
		}
		opts.Dir = dir
	}
	if opts.Dir == "" {
		if prev.found && prev.dir != "" {
			opts.Dir = prev.dir
		} else {
			opts.Dir = defaultDir()
		}
	}
	if uninstallMode && silent {
		doUninstall()
		return
	}

	call(pSetProcessDPIAware)
	call(pCoInitializeEx, 0, 2)
	icc := INITCOMMONCONTROLSEX{DwSize: 8, DwICC: 0x20 | 0x4 | 0x4000} // progress, bar, standard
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
	hFont = font(9, 400)
	hBold = font(9, 700)
	hBig = font(13, 700)
	whiteBrush = call(pGetStockObject, 0)

	registerClass(wizClass, wizProc)
	registerClass(langClass, langProc)

	if uninstallMode {
		createWizard()
	} else {
		createLangDialog()
	}
	var m MSG
	for call(pGetMessageW, uintptr(unsafe.Pointer(&m)), 0, 0, 0) > 0 {
		dlg := hWiz
		if hLang != 0 {
			dlg = hLang
		}
		if dlg != 0 && call(pIsDialogMessageW, dlg, uintptr(unsafe.Pointer(&m))) != 0 {
			continue
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&m)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&m)))
	}
}

func font(pt int32, weight int32) uintptr {
	return call(pCreateFontW, uintptr(int64(-(pt * dpi / 72))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(wstr("Segoe UI"))))
}

func registerClass(name string, proc func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr) {
	wc := WNDCLASSEXW{
		LpfnWndProc:   syscall.NewCallback(proc),
		HInstance:     hInst,
		HIcon:         hIcon,
		HIconSm:       hIconSm,
		HCursor:       call(pLoadCursorW, 0, 32512),
		HbrBackground: 16,
		LpszClassName: wstr(name),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
}

func rtlEx() uintptr {
	if lang == 0 {
		return WS_EX_RTLREAD
	}
	return 0
}

func mk(parent uintptr, pg int, class, text string, style, ex uintptr, x, y, w, h int32, id int, f uintptr) uintptr {
	hw := call(pCreateWindowExW, ex, uintptr(unsafe.Pointer(wstr(class))), uintptr(unsafe.Pointer(wstr(text))),
		WS_CHILD|WS_VISIBLE|style, uintptr(scale(x)), uintptr(scale(y)), uintptr(scale(w)), uintptr(scale(h)),
		parent, uintptr(id), hInst, 0)
	if f == 0 {
		f = hFont
	}
	sendMsg(hw, WM_SETFONT, f, 1)
	if pg >= 0 {
		ctls = append(ctls, wctl{hw, pg})
	}
	return hw
}

func toBottom(h uintptr) { call(pSetWindowPos, h, 1, 0, 0, 0, 0, 0x1|0x2|0x10) }

func centerWindow(w, h int32) (int32, int32) {
	sw := int32(call(pGetSystemMetrics, 0))
	sh := int32(call(pGetSystemMetrics, 1))
	return (sw - w) / 2, (sh - h) / 2
}

func msgBox(text string, flags uintptr) uintptr {
	if lang == 0 {
		flags |= MB_RTLREADING | MB_RIGHT
	}
	owner := hWiz
	if owner == 0 {
		owner = hLang
	}
	return call(pMessageBoxW, owner, uintptr(unsafe.Pointer(wstr(text))), uintptr(unsafe.Pointer(wstr(T("تثبيت شلبي سيرش", "Shalabi Search Setup")))), flags)
}

// ---------------- language dialog ----------------

func createLangDialog() {
	w, h := scale(330), scale(170)
	x, y := centerWindow(w, h)
	hLang = call(pCreateWindowExW, 0x1, uintptr(unsafe.Pointer(wstr(langClass))), uintptr(unsafe.Pointer(wstr("Installer Language / لغة المثبت"))),
		WS_POPUP|WS_CAP|WS_SYSM, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, hInst, 0)
	ic := mk(hLang, -1, "STATIC", "", SS_ICON, 0, 14, 14, 32, 32, 0, 0)
	sendMsg(ic, STM_SETICON, hIcon, 0)
	mk(hLang, -1, "STATIC", "يرجى اختيار لغة برنامج التثبيت\r\nPlease select the language of the installer", 0, 0, 60, 14, 250, 36, 0, 0)
	hLangCombo = mk(hLang, -1, "COMBOBOX", "", 0x3|WS_VSCR|WS_TABSTOP, 0, 60, 58, 250, 200, 50, 0)
	sendMsg(hLangCombo, CB_ADDSTR, 0, uintptr(unsafe.Pointer(wstr("العربية"))))
	sendMsg(hLangCombo, CB_ADDSTR, 0, uintptr(unsafe.Pointer(wstr("English"))))
	sendMsg(hLangCombo, CB_SETSEL, uintptr(lang), 0)
	ok := mk(hLang, -1, "BUTTON", "OK", BS_DEFPUSH|WS_TABSTOP, 0, 154, 96, 75, 24, idNext, 0)
	mk(hLang, -1, "BUTTON", "Cancel", WS_TABSTOP, 0, 235, 96, 75, 24, idCancel, 0)
	call(pShowWindow, hLang, SW_SHOW)
	call(pSetForegroundWindow, hLang)
	call(pSetFocus, ok)
}

func langProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case WM_COMMAND:
		switch wp & 0xFFFF {
		case idNext:
			lang = int(int32(sendMsg(hLangCombo, CB_GETSEL, 0, 0)))
			if lang < 0 {
				lang = 0
			}
			h := hLang
			hLang = 0
			call(pDestroyWindow, h)
			createWizard()
			return 0
		case idCancel:
			call(pPostQuitMessage, 0)
			return 0
		}
	case WM_CLOSE:
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}

// ---------------- wizard ----------------

func createWizard() {
	ex := uintptr(0x1) // WS_EX_DLGMODALFRAME
	if lang == 0 {
		ex |= WS_EX_LAYOUTRTL
	}
	cw, ch := scale(497), scale(360)
	rc := RECT{0, 0, cw, ch}
	style := uintptr(WS_POPUP | WS_CAP | WS_SYSM | WS_MINBOX)
	user32.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&rc)), style, 0, ex)
	w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
	x, y := centerWindow(w, h)
	title := T("إعداد شلبي سيرش "+version, "Shalabi Search "+version+" Setup")
	if uninstallMode {
		title = T("إزالة شلبي سيرش", "Shalabi Search Uninstall")
	}
	hWiz = call(pCreateWindowExW, ex, uintptr(unsafe.Pointer(wstr(wizClass))), uintptr(unsafe.Pointer(wstr(title))),
		style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, hInst, 0)
	r := rtlEx()

	// header
	hTitle = mk(hWiz, -1, "STATIC", "", 0, r, 14, 10, 400, 18, idHdrTitle, hBold)
	hSub = mk(hWiz, -1, "STATIC", "", 0, r, 24, 30, 400, 18, idHdrSub, 0)
	hHdrIcon = mk(hWiz, -1, "STATIC", "", SS_ICON, 0, 452, 12, 32, 32, idHdrIcon, 0)
	sendMsg(hHdrIcon, STM_SETICON, hIcon, 0)
	hHdrBg = mk(hWiz, -1, "STATIC", "", 0, 0, 0, 0, 497, 58, idHdr, 0)
	toBottom(hHdrBg)
	mk(hWiz, -1, "STATIC", "", SS_ETCHEDH, 0, 0, 58, 497, 2, 0, 0)
	mk(hWiz, -1, "STATIC", T("شلبي سيرش ", "Shalabi Search ")+version, 0, r, 8, 304, 140, 16, 0, 0)
	mk(hWiz, -1, "STATIC", "", SS_ETCHEDH, 0, 150, 311, 340, 2, 0, 0)
	hBtnBack = mk(hWiz, -1, "BUTTON", T("< السابق", "< Back"), WS_TABSTOP, 0, 245, 324, 75, 24, idBack, 0)
	hBtnNext = mk(hWiz, -1, "BUTTON", T("التالي >", "Next >"), BS_DEFPUSH|WS_TABSTOP, 0, 320, 324, 75, 24, idNext, 0)
	hBtnCancel = mk(hWiz, -1, "BUTTON", T("إلغاء", "Cancel"), WS_TABSTOP, 0, 408, 324, 75, 24, idCancel, 0)

	// license page
	mk(hWiz, pgLicense, "STATIC", T("اضغط Page Down لرؤية بقية الاتفاقية.", "Press Page Down to see the rest of the agreement."), 0, r, 22, 68, 455, 18, 0, 0)
	hLicense = mk(hWiz, pgLicense, "EDIT", strings.ReplaceAll(licenseText(), "\n", "\r\n"),
		ES_MULTI|ES_READONLY|ES_AUTOV|WS_VSCR|WS_TABSTOP, WS_EX_CLIENTEDGE|r, 22, 88, 455, 160, idLicense, 0)
	mk(hWiz, pgLicense, "STATIC", T("إذا كنت توافق على شروط الاتفاقية، اضغط \"أوافق\" للمتابعة. يجب الموافقة على الاتفاقية لتثبيت شلبي سيرش.",
		"If you accept the terms of the agreement, click I Agree to continue. You must accept the agreement to install Shalabi Search."), 0, r, 22, 256, 455, 40, 0, 0)

	// directory page
	mk(hWiz, pgDir, "STATIC", T("سيقوم المثبت بتثبيت شلبي سيرش في المجلد التالي. للتثبيت في مجلد آخر، اضغط \"استعراض\" واختر مجلداً آخر. اضغط \"التالي\" للمتابعة.",
		"Setup will install Shalabi Search in the following folder. To install in a different folder, click Browse and select another folder. Click Next to continue."), 0, r, 22, 72, 455, 52, 0, 0)
	g := mk(hWiz, pgDir, "BUTTON", T("المجلد الهدف", "Destination Folder"), BS_GROUPBOX, r, 22, 140, 455, 58, 0, 0)
	hDirEdit = mk(hWiz, pgDir, "EDIT", opts.Dir, ES_AUTOHSCROLL|WS_TABSTOP, WS_EX_CLIENTEDGE, 36, 162, 330, 24, idDirEdit, 0)
	mk(hWiz, pgDir, "BUTTON", T("استعراض...", "Browse..."), WS_TABSTOP, 0, 376, 162, 88, 24, idBrowse, 0)
	toBottom(g)
	hSpaceReq = mk(hWiz, pgDir, "STATIC", "", 0, r, 22, 236, 455, 18, 0, 0)
	hSpaceFree = mk(hWiz, pgDir, "STATIC", "", 0, r, 22, 256, 455, 18, 0, 0)

	// options page
	g2 := mk(hWiz, pgOptions, "BUTTON", T("موقع الإعدادات والبيانات", "Settings and data location"), BS_GROUPBOX, r, 22, 66, 455, 70, 0, 0)
	hRadioApp = mk(hWiz, pgOptions, "BUTTON", T(`حفظ الإعدادات والبيانات في %APPDATA%\ShalabiSearch`, `Store settings and data in %APPDATA%\ShalabiSearch`),
		BS_AUTORADIO|WS_GROUP|WS_TABSTOP, r, 36, 86, 430, 20, 0, 0)
	hRadioDir = mk(hWiz, pgOptions, "BUTTON", T("حفظ الإعدادات والبيانات في مجلد التثبيت", "Store settings and data in the installation folder"),
		BS_AUTORADIO, r, 36, 108, 430, 20, 0, 0)
	toBottom(g2)
	if opts.Portable {
		sendMsg(hRadioDir, BM_SETCHK, 1, 0)
	} else {
		sendMsg(hRadioApp, BM_SETCHK, 1, 0)
	}
	oy := int32(140)
	addChk := func(text string, p *bool) {
		h := mk(hWiz, pgOptions, "BUTTON", text, BS_AUTOCHECK|WS_TABSTOP|WS_GROUP, r, 22, oy, 455, 20, 0, 0)
		if *p {
			sendMsg(h, BM_SETCHK, 1, 0)
		}
		chkMap = append(chkMap, chk{h, p})
		oy += 20
	}
	addChk(T("تشغيل كمسؤول (فهرسة فورية وتحديث لحظي)", "Run as administrator (instant indexing and live updates)"), &opts.RunAsAdmin)
	addChk(T("تشغيل شلبي سيرش عند بدء النظام", "Start Shalabi Search on system startup"), &opts.Startup)
	addChk(T("تثبيت قوائم المجلدات (البحث بشلبي سيرش...)", "Install folder context menus (Search with Shalabi Search...)"), &opts.ContextMenu)
	addChk(T("تثبيت اختصارات قائمة ابدأ", "Install Start menu shortcuts"), &opts.StartMenu)
	addChk(T("تثبيت اختصار على سطح المكتب", "Install Desktop shortcut"), &opts.Desktop)
	addChk(T("تثبيت اختصار التشغيل السريع", "Install Quick launch shortcut"), &opts.QuickLaunch)
	mk(hWiz, pgOptions, "STATIC", T("تنبيه: هذه الخيارات تغيّر إعدادات النظام (مهمة بدء التشغيل وقائمة المستكشف) وتُزال عند إلغاء التثبيت. عند التشغيل كمسؤول قد يفعّل البرنامج سجل تغييرات NTFS (USN Journal)، وهو ميزة مدمجة في ويندوز تبقى مفعّلة.",
		"Note: these options change system settings (startup task, Explorer menu) and are removed on uninstall. When run as administrator the program may enable the NTFS change journal (USN Journal), a built-in Windows feature that stays enabled."), 0, r, 22, oy+2, 455, 42, 0, 0)

	// install page (shared with uninstall progress)
	for _, pg := range []int{pgInstall, pgUInstall} {
		_ = pg
	}
	hStatusLbl = mk(hWiz, pgInstall, "STATIC", "", 0, r, 22, 72, 455, 18, 0, 0)
	hProg = mk(hWiz, pgInstall, "msctls_progress32", "", 0, 0, 22, 94, 455, 18, 0, 0)
	sendMsg(hProg, PBM_SETRANGE32, 0, 100)
	hLog = mk(hWiz, pgInstall, "LISTBOX", "", WS_VSCR|0x100 /*LBS_NOINTEGRALHEIGHT*/, WS_EX_CLIENTEDGE|r, 22, 122, 455, 170, 0, 0)

	// finish page
	hFinTitle = mk(hWiz, pgFinish, "STATIC", "", 0, r, 22, 76, 455, 28, 0, hBig)
	hFinText = mk(hWiz, pgFinish, "STATIC", "", 0, r, 22, 116, 455, 60, 0, 0)
	hRunAfter = mk(hWiz, pgFinish, "BUTTON", T("تشغيل شلبي سيرش", "Run Shalabi Search"), BS_AUTOCHECK|WS_TABSTOP, r, 22, 190, 455, 20, 0, 0)
	sendMsg(hRunAfter, BM_SETCHK, 1, 0)

	// uninstall confirm
	mk(hWiz, pgUConfirm, "STATIC", T("سيتم إزالة شلبي سيرش من المجلد التالي. اضغط \"إزالة\" للمتابعة.",
		"Shalabi Search will be uninstalled from the following folder. Click Uninstall to start the uninstallation."), 0, r, 22, 72, 455, 40, 0, 0)
	mk(hWiz, pgUConfirm, "STATIC", T("الإزالة من:", "Uninstalling from:"), 0, r, 22, 124, 90, 18, 0, 0)
	mk(hWiz, pgUConfirm, "EDIT", opts.Dir, ES_AUTOHSCROLL|ES_READONLY, WS_EX_CLIENTEDGE, 112, 121, 365, 24, 0, 0)
	hRemoveData = mk(hWiz, pgUConfirm, "BUTTON", T("حذف الإعدادات والفهرس المحفوظ أيضاً", "Also delete settings and the saved index"), BS_AUTOCHECK|WS_TABSTOP, r, 22, 162, 455, 20, 0, 0)

	for _, c := range ctls {
		call(pShowWindow, c.h, SW_HIDE)
	}
	if uninstallMode {
		showPage(pgUConfirm)
	} else {
		showPage(pgLicense)
	}
	call(pShowWindow, hWiz, SW_SHOW)
	call(pSetForegroundWindow, hWiz)
}

func setText(h uintptr, s string) { call(pSetWindowTextW, h, uintptr(unsafe.Pointer(wstr(s)))) }

func enable(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	call(pEnableWindow, h, v)
}

func showPage(p int) {
	page = p
	vis := p
	if p == pgUInstall {
		vis = pgInstall
	}
	if p == pgUFinish {
		vis = pgFinish
	}
	for _, c := range ctls {
		if c.page == vis {
			call(pShowWindow, c.h, SW_SHOW)
		} else {
			call(pShowWindow, c.h, SW_HIDE)
		}
	}
	enable(hBtnBack, p == pgDir || p == pgOptions)
	enable(hBtnNext, true)
	enable(hBtnCancel, true)
	setText(hBtnNext, T("التالي >", "Next >"))
	setText(hBtnCancel, T("إلغاء", "Cancel"))
	switch p {
	case pgLicense:
		setText(hTitle, T("اتفاقية الترخيص", "License Agreement"))
		setText(hSub, T("يرجى مراجعة شروط الترخيص قبل تثبيت شلبي سيرش.", "Please review the license terms before installing Shalabi Search."))
		setText(hBtnNext, T("أوافق", "I &Agree"))
	case pgDir:
		setText(hTitle, T("اختيار موقع التثبيت", "Choose Install Location"))
		setText(hSub, T("اختر المجلد الذي سيُثبَّت فيه شلبي سيرش.", "Choose the folder in which to install Shalabi Search."))
		updateSpace()
	case pgOptions:
		setText(hTitle, T("اختيار خيارات التثبيت", "Select Install Options"))
		setText(hSub, T("اختر أي خيارات إضافية للتثبيت.", "Choose any additional install options."))
		setText(hBtnNext, T("تثبيت", "&Install"))
	case pgInstall:
		setText(hTitle, T("جاري التثبيت", "Installing"))
		setText(hSub, T("يرجى الانتظار أثناء تثبيت شلبي سيرش.", "Please wait while Shalabi Search is being installed."))
		enable(hBtnNext, false)
		enable(hBtnCancel, false)
	case pgFinish:
		setText(hTitle, T("اكتمل التثبيت", "Installation Complete"))
		setText(hSub, T("تم التثبيت بنجاح.", "Setup was completed successfully."))
		setText(hFinTitle, T("إكمال تثبيت شلبي سيرش", "Completing Shalabi Search Setup"))
		setText(hFinText, T("تم تثبيت شلبي سيرش على جهازك.\r\n\r\nاضغط \"إنهاء\" لإغلاق المثبت.", "Shalabi Search has been installed on your computer.\r\n\r\nClick Finish to close Setup."))
		setText(hBtnNext, T("إنهاء", "&Finish"))
		enable(hBtnCancel, false)
	case pgUConfirm:
		setText(hTitle, T("إزالة شلبي سيرش", "Uninstall Shalabi Search"))
		setText(hSub, T("إزالة شلبي سيرش من جهازك.", "Remove Shalabi Search from your computer."))
		setText(hBtnNext, T("إزالة", "&Uninstall"))
	case pgUInstall:
		setText(hTitle, T("جاري الإزالة", "Uninstalling"))
		setText(hSub, T("يرجى الانتظار أثناء إزالة شلبي سيرش.", "Please wait while Shalabi Search is being uninstalled."))
		enable(hBtnNext, false)
		enable(hBtnCancel, false)
	case pgUFinish:
		setText(hTitle, T("اكتملت الإزالة", "Uninstallation Complete"))
		setText(hSub, T("تمت الإزالة بنجاح.", "Uninstall was completed successfully."))
		setText(hFinTitle, T("اكتملت إزالة شلبي سيرش", "Completing Shalabi Search Uninstall"))
		setText(hFinText, T("تمت إزالة شلبي سيرش من جهازك.\r\n\r\nاضغط \"إنهاء\" للإغلاق.", "Shalabi Search has been uninstalled from your computer.\r\n\r\nClick Finish to close."))
		call(pShowWindow, hRunAfter, SW_HIDE)
		setText(hBtnNext, T("إنهاء", "&Finish"))
		enable(hBtnCancel, false)
	}
}

func getText(h uintptr) string {
	n := call(pGetWindowTextLengthW, h)
	buf := make([]uint16, n+1)
	call(pGetWindowTextW, h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func humanSize(n uint64) string {
	f := float64(n)
	switch {
	case f >= 1<<30:
		return fmt.Sprintf("%.1f GB", f/(1<<30))
	case f >= 1<<20:
		return fmt.Sprintf("%.1f MB", f/(1<<20))
	}
	return fmt.Sprintf("%.0f KB", f/1024)
}

func updateSpace() {
	setText(hSpaceReq, T("المساحة المطلوبة: ", "Space required: ")+humanSize(uint64(len(payloadExe)*2)))
	d := getText(hDirEdit)
	root := filepath.VolumeName(d) + `\`
	var free, total, tfree uint64
	if call(pGetDiskFreeSpaceExW, uintptr(unsafe.Pointer(wstr(root))), uintptr(unsafe.Pointer(&free)),
		uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&tfree))) != 0 {
		setText(hSpaceFree, T("المساحة المتاحة: ", "Space available: ")+humanSize(free))
	} else {
		setText(hSpaceFree, "")
	}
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

func browse() {
	disp := make([]uint16, 260)
	bi := BROWSEINFOW{HwndOwner: hWiz, PszDisplayName: &disp[0],
		LpszTitle: wstr(T("اختر المجلد الذي سيُثبَّت فيه شلبي سيرش:", "Select the folder to install Shalabi Search in:")), UlFlags: 0x1 | 0x40}
	pidl := call(pSHBrowseForFolderW, uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return
	}
	buf := make([]uint16, 520)
	if call(pSHGetPathFromIDListW, pidl, uintptr(unsafe.Pointer(&buf[0]))) != 0 {
		p := syscall.UTF16ToString(buf)
		if !strings.EqualFold(filepath.Base(p), "Shalabi Search") {
			p = filepath.Join(p, "Shalabi Search")
		}
		setText(hDirEdit, p)
		updateSpace()
	}
	call(pCoTaskMemFree, pidl)
}

func collect() {
	for _, c := range chkMap {
		*c.p = sendMsg(c.h, BM_GETCHK, 0, 0) == 1
	}
	opts.Portable = sendMsg(hRadioDir, BM_GETCHK, 0, 0) == 1
}

func startWork() {
	working = true
	sendMsg(hProg, PBM_SETPOS, 0, 0)
	if uninstallMode {
		opts.RemoveData = sendMsg(hRemoveData, BM_GETCHK, 0, 0) == 1
		showPage(pgUInstall)
		setText(hStatusLbl, T("جاري الإزالة...", "Uninstalling..."))
	} else {
		showPage(pgInstall)
		setText(hStatusLbl, T("جاري التثبيت...", "Installing..."))
	}
	go func() {
		var err error
		if uninstallMode {
			err = doUninstall()
		} else {
			err = doInstall()
		}
		workErr = err
		call(pPostMessageW, hWiz, msgDone, 0, 0)
	}()
}

func next() {
	switch page {
	case pgLicense:
		showPage(pgDir)
	case pgDir:
		d := strings.TrimSpace(getText(hDirEdit))
		if d == "" || !filepath.IsAbs(d) {
			msgBox(T("يرجى اختيار مجلد صحيح للتثبيت.", "Please choose a valid installation folder."), MB_ICONERR)
			return
		}
		opts.Dir = filepath.Clean(d)
		showPage(pgOptions)
	case pgOptions:
		collect()
		startWork()
	case pgInstall, pgUInstall:
		if done {
			if page == pgInstall {
				showPage(pgFinish)
			} else {
				showPage(pgUFinish)
			}
		}
	case pgFinish:
		if sendMsg(hRunAfter, BM_GETCHK, 0, 0) == 1 {
			exe := filepath.Join(opts.Dir, "ShalabiSearch.exe")
			call(pShellExecuteW, 0, uintptr(unsafe.Pointer(wstr("open"))), uintptr(unsafe.Pointer(wstr(exe))), 0,
				uintptr(unsafe.Pointer(wstr(opts.Dir))), SW_SHOWNORMAL)
		}
		call(pDestroyWindow, hWiz)
	case pgUConfirm:
		startWork()
	case pgUFinish:
		call(pDestroyWindow, hWiz)
	}
}

func back() {
	switch page {
	case pgDir:
		showPage(pgLicense)
	case pgOptions:
		collect()
		showPage(pgDir)
	}
}

func cancel() {
	if working && !done {
		return
	}
	if page == pgFinish || page == pgUFinish {
		call(pDestroyWindow, hWiz)
		return
	}
	q := T("هل تريد حقاً الخروج من برنامج التثبيت؟", "Are you sure you want to quit Shalabi Search Setup?")
	if uninstallMode {
		q = T("هل تريد إلغاء الإزالة؟", "Are you sure you want to cancel the uninstall?")
	}
	if msgBox(q, MB_YESNO|MB_ICONQ) == 6 {
		call(pDestroyWindow, hWiz)
	}
}

func wizProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case WM_COMMAND:
		id := wp & 0xFFFF
		code := (wp >> 16) & 0xFFFF
		switch id {
		case idNext:
			next()
		case idBack:
			back()
		case idCancel:
			cancel()
		case idBrowse:
			browse()
		case idDirEdit:
			if code == EN_CHANGE && page == pgDir {
				updateSpace()
			}
		}
		return 0
	case msgLog:
		logMu.Lock()
		lines := logLines[logPos:]
		logPos = len(logLines)
		p := progress
		logMu.Unlock()
		for _, l := range lines {
			sendMsg(hLog, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(wstr(l))))
			setText(hStatusLbl, l)
		}
		if n := sendMsg(hLog, LB_GETCOUNT, 0, 0); n > 0 {
			sendMsg(hLog, LB_SETTOPINDEX, n-1, 0)
		}
		sendMsg(hProg, PBM_SETPOS, uintptr(p), 0)
		return 0
	case msgDone:
		done = true
		working = false
		if workErr != nil {
			setText(hTitle, T("فشل التثبيت", "Installation Failed"))
			setText(hSub, T("لم يكتمل التثبيت.", "Setup was not completed successfully."))
			setText(hStatusLbl, workErr.Error())
			msgBox(workErr.Error(), MB_ICONERR)
			setText(hBtnCancel, T("إغلاق", "Close"))
			enable(hBtnCancel, true)
			page = pgFinish // cancel closes
			enable(hBtnNext, false)
			return 0
		}
		if page == pgInstall {
			setText(hTitle, T("اكتمل التثبيت", "Installation Complete"))
			setText(hSub, T("تم التثبيت بنجاح.", "Setup was completed successfully."))
		} else {
			setText(hTitle, T("اكتملت الإزالة", "Uninstallation Complete"))
			setText(hSub, T("تمت الإزالة بنجاح.", "Uninstall was completed successfully."))
		}
		enable(hBtnNext, true)
		call(pSetFocus, hBtnNext)
		return 0
	case WM_CTLCOLORSTATIC, WM_CTLCOLOREDIT:
		ctl := lp
		if ctl == hHdrBg || ctl == hTitle || ctl == hSub || ctl == hHdrIcon || ctl == hLicense {
			call(pSetBkColor, wp, 0xFFFFFF)
			return whiteBrush
		}
		if msg == WM_CTLCOLORSTATIC && ctl != hDirEdit {
			call(pSetBkMode, wp, 1)
			return call(pGetSysColorBrush, 15) // COLOR_BTNFACE
		}
	case WM_CLOSE:
		cancel()
		return 0
	case WM_DESTROY:
		call(pPostQuitMessage, 0)
		return 0
	}
	return call(pDefWindowProcW, hwnd, uintptr(msg), wp, lp)
}
