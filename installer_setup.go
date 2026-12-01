//go:build windows && installer

package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

// version is set at build time: -ldflags "-X main.version=..."
var version = "dev"

//go:embed payload/ShalabiSearch.exe
var payloadExe []byte

const (
	uninstKey         = `Software\Microsoft\Windows\CurrentVersion\Uninstall\ShalabiSearch`
	appClass          = "ShalabiSearchWnd"
	wizClass          = "ShalabiSetupWizard"
	langClass         = "ShalabiSetupLanguage"
	hklm              = 0x80000002
	hkcuRoot          = 0x80000001
	keyAll            = 0xF003F | 0x100 // KEY_ALL_ACCESS | KEY_WOW64_64KEY
	keyRead           = 0x20019 | 0x100
	BS_GROUPBOX       = 0x7
	BS_AUTORADIO      = 0x9
	BS_AUTOCHECK      = 0x3
	BS_DEFPUSH        = 0x1
	WS_GROUP          = 0x00020000
	SS_ICON           = 0x3
	SS_ETCHEDH        = 0x10
	ES_MULTI          = 0x4
	ES_READONLY       = 0x800
	ES_AUTOV          = 0x40
	WS_VSCR           = 0x00200000
	WS_CAP            = 0x00C00000
	WS_SYSM           = 0x00080000
	WS_MINBOX         = 0x00020000
	WS_EX_LAYOUTRTL   = 0x00400000
	WS_EX_RTLREAD     = 0x2000
	WS_CLIPSIB        = 0x04000000
	BM_GETCHK         = 0xF0
	BM_SETCHK         = 0xF1
	STM_SETICON       = 0x170
	PBM_SETRANGE32    = 0x406
	PBM_SETPOS        = 0x402
	LB_ADDSTRING      = 0x180
	LB_GETCOUNT       = 0x18B
	LB_SETTOPINDEX    = 0x197
	CB_ADDSTR         = 0x143
	CB_SETSEL         = 0x14E
	CB_GETSEL         = 0x147
	WM_CTLCOLORSTATIC = 0x138
	WM_CTLCOLOREDIT   = 0x133
	MB_YESNO          = 0x4
	MB_ICONQ          = 0x20
	MB_ICONERR        = 0x10

	idNext     = 1
	idCancel   = 2
	idBack     = 3
	idBrowse   = 10
	idDirEdit  = 11
	idHdr      = 20
	idHdrTitle = 21
	idHdrSub   = 22
	idHdrIcon  = 23
	idLicense  = 30

	WS_POPUP = 0x80000000
	SW_HIDE  = 0
	msgLog   = WM_APP + 1
	msgDone  = WM_APP + 2
)

var lang = 0 // 0 Arabic, 1 English

func T(ar, en string) string {
	if lang == 1 {
		return en
	}
	return ar
}

func pname() string { return T("شلبي سيرش", "Shalabi Search") }

var (
	pSHBrowseForFolderW   = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW = shell32.NewProc("SHGetPathFromIDListW")
	pSHGetFolderPathW     = shell32.NewProc("SHGetFolderPathW")
	pCoCreateInstance     = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	pGetDiskFreeSpaceExW  = kernel32.NewProc("GetDiskFreeSpaceExW")
	pMoveFileExW          = kernel32.NewProc("MoveFileExW")
	pGetStockObject       = gdi32.NewProc("GetStockObject")
	pSetBkMode            = gdi32.NewProc("SetBkMode")
	pSetBkColor           = gdi32.NewProc("SetBkColor")
	pGetSysColor          = user32.NewProc("GetSysColor")
	advapi32              = syscall.NewLazyDLL("advapi32.dll")
	pRegCreateKeyExW      = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueExW       = advapi32.NewProc("RegSetValueExW")
	pRegDeleteTreeW       = advapi32.NewProc("RegDeleteTreeW")
	pRegCloseKey          = advapi32.NewProc("RegCloseKey")
	pRegOpenKeyExW        = advapi32.NewProc("RegOpenKeyExW")
	pRegQueryValueExW     = advapi32.NewProc("RegQueryValueExW")
)

// ---------------- options chosen by the user ----------------

type installOpts struct {
	Dir         string
	Portable    bool
	RunAsAdmin  bool
	Startup     bool
	ContextMenu bool
	StartMenu   bool
	Desktop     bool
	QuickLaunch bool
	RemoveData  bool
	RunAfter    bool
}

var opts = installOpts{RunAsAdmin: true, Startup: true, ContextMenu: true, StartMenu: true, Desktop: true, RunAfter: true}

// ---------------- registry ----------------

func regOpen(root uintptr, key string, access uintptr, create bool) uintptr {
	var h uintptr
	var r uintptr
	if create {
		r = call(pRegCreateKeyExW, root, uintptr(unsafe.Pointer(wstr(key))), 0, 0, 0, access, 0, uintptr(unsafe.Pointer(&h)), 0)
	} else {
		r = call(pRegOpenKeyExW, root, uintptr(unsafe.Pointer(wstr(key))), 0, access, uintptr(unsafe.Pointer(&h)))
	}
	if r != 0 {
		return 0
	}
	return h
}

func regSetStr(h uintptr, name, val string) {
	u := utf16.Encode([]rune(val + "\x00"))
	call(pRegSetValueExW, h, uintptr(unsafe.Pointer(wstr(name))), 0, 1, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
}

func regSetDword(h uintptr, name string, v uint32) {
	call(pRegSetValueExW, h, uintptr(unsafe.Pointer(wstr(name))), 0, 4, uintptr(unsafe.Pointer(&v)), 4)
}

func regGetStr(h uintptr, name string) string {
	buf := make([]uint16, 2048)
	n := uint32(len(buf) * 2)
	var typ uint32
	if call(pRegQueryValueExW, h, uintptr(unsafe.Pointer(wstr(name))), 0, uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))) != 0 || typ != 1 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func regGetDword(h uintptr, name string, def bool) bool {
	var v, typ uint32
	n := uint32(4)
	if call(pRegQueryValueExW, h, uintptr(unsafe.Pointer(wstr(name))), 0, uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&n))) != 0 || typ != 4 {
		return def
	}
	return v != 0
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

// previous installation (if any)
type prevInstall struct {
	found                    bool
	dir                      string
	startMenuDir, desktopLnk string
	quickLaunchLnk           string
}

func readPrevious() prevInstall {
	var p prevInstall
	h := regOpen(hklm, uninstKey, keyRead, false)
	if h == 0 {
		return p
	}
	defer call(pRegCloseKey, h)
	p.found = true
	p.dir = regGetStr(h, "InstallLocation")
	p.startMenuDir = regGetStr(h, "StartMenuFolder")
	p.desktopLnk = regGetStr(h, "DesktopShortcut")
	p.quickLaunchLnk = regGetStr(h, "QuickLaunchShortcut")
	if regGetDword(h, "InstallLanguageEnglish", false) {
		lang = 1
	}
	opts.Portable = regGetDword(h, "Portable", opts.Portable)
	opts.RunAsAdmin = regGetDword(h, "RunAsAdmin", opts.RunAsAdmin)
	opts.Startup = regGetDword(h, "RunOnStartup", opts.Startup)
	opts.ContextMenu = regGetDword(h, "FolderContextMenu", opts.ContextMenu)
	opts.StartMenu = regGetDword(h, "StartMenuShortcuts", opts.StartMenu)
	opts.Desktop = regGetDword(h, "DesktopShortcutOn", opts.Desktop)
	opts.QuickLaunch = regGetDword(h, "QuickLaunchShortcutOn", opts.QuickLaunch)
	return p
}

// ---------------- shell helpers ----------------

func folderPath(csidl uintptr) string {
	buf := make([]uint16, 520)
	if call(pSHGetFolderPathW, 0, csidl, 0, 0, uintptr(unsafe.Pointer(&buf[0]))) != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

type GUID struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

var (
	clsidShellLink = GUID{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = GUID{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = GUID{0x0000010b, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

func vtbl(obj uintptr) *[32]uintptr {
	return (*[32]uintptr)(unsafe.Pointer(*(*uintptr)(unsafe.Pointer(obj))))
}

// createShortcut writes a .lnk file through the IShellLink COM interface.
func createShortcut(lnk, target, args, desc string) error {
	var psl uintptr
	hr := call(pCoCreateInstance, uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1,
		uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&psl)))
	if hr != 0 || psl == 0 {
		return fmt.Errorf("CoCreateInstance 0x%x", hr)
	}
	vt := vtbl(psl)
	t, wd, d, a, ic := wstr(target), wstr(filepath.Dir(target)), wstr(desc), wstr(args), wstr(target)
	syscall.SyscallN(vt[20], psl, uintptr(unsafe.Pointer(t)))     // SetPath
	syscall.SyscallN(vt[9], psl, uintptr(unsafe.Pointer(wd)))     // SetWorkingDirectory
	syscall.SyscallN(vt[7], psl, uintptr(unsafe.Pointer(d)))      // SetDescription
	syscall.SyscallN(vt[11], psl, uintptr(unsafe.Pointer(a)))     // SetArguments
	syscall.SyscallN(vt[17], psl, uintptr(unsafe.Pointer(ic)), 0) // SetIconLocation
	var ppf uintptr
	syscall.SyscallN(vt[0], psl, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&ppf)))
	var err error
	if ppf != 0 {
		p := wstr(lnk)
		r, _, _ := syscall.SyscallN(vtbl(ppf)[6], ppf, uintptr(unsafe.Pointer(p)), 1) // Save
		if r != 0 {
			err = fmt.Errorf("Save 0x%x", r)
		}
		syscall.SyscallN(vtbl(ppf)[2], ppf)
		runtime.KeepAlive(p)
	} else {
		err = fmt.Errorf("no IPersistFile")
	}
	syscall.SyscallN(vt[2], psl)
	runtime.KeepAlive(t)
	runtime.KeepAlive(wd)
	runtime.KeepAlive(d)
	runtime.KeepAlive(a)
	runtime.KeepAlive(ic)
	return err
}

func hidden(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c.Run()
}

func closeRunningApp() {
	for i := 0; i < 60; i++ {
		h := call(pFindWindowW, uintptr(unsafe.Pointer(wstr(appClass))), 0)
		if h == 0 {
			return
		}
		if i%10 == 0 {
			call(pPostMessageW, h, WM_COMMAND, 1002, 0) // the app's "Exit" command
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func writeFileRetry(path string, data []byte) error {
	var err error
	for i := 0; i < 30; i++ {
		tmp := path + ".new"
		if err = os.WriteFile(tmp, data, 0755); err == nil {
			os.Remove(path)
			if err = os.Rename(tmp, path); err == nil {
				return nil
			}
			os.Remove(tmp)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

// ---------------- install / uninstall work ----------------

var (
	logMu    sync.Mutex
	logLines []string
	logPos   int
	progress int
	workErr  error
)

func logf(format string, a ...any) {
	logMu.Lock()
	logLines = append(logLines, fmt.Sprintf(format, a...))
	logMu.Unlock()
	call(pPostMessageW, hWiz, msgLog, 0, 0)
}

func setProgress(p int) {
	logMu.Lock()
	progress = p
	logMu.Unlock()
	call(pPostMessageW, hWiz, msgLog, 0, 0)
}

func removeShortcuts(p prevInstall) {
	if p.startMenuDir != "" {
		os.RemoveAll(p.startMenuDir)
	}
	if p.desktopLnk != "" {
		os.Remove(p.desktopLnk)
	}
	if p.quickLaunchLnk != "" {
		os.Remove(p.quickLaunchLnk)
	}
}

func doInstall() error {
	runtime.LockOSThread()
	call(pCoInitializeEx, 0, 2)
	prev := readPreviousKeepLang()
	dir := opts.Dir
	setProgress(5)
	logf(T("إغلاق شلبي سيرش إن كان يعمل...", "Closing Shalabi Search if running..."))
	closeRunningApp()
	setProgress(10)
	logf(T("مجلد الإخراج: %s", "Output folder: %s"), dir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	exe := filepath.Join(dir, "ShalabiSearch.exe")
	logf(T("استخراج: %s", "Extract: %s"), "ShalabiSearch.exe")
	if err := writeFileRetry(exe, payloadExe); err != nil {
		return fmt.Errorf(T("تعذّر كتابة الملف (قد يكون البرنامج يعمل): %v", "Could not write the file (is the program running?): %v"), err)
	}
	setProgress(40)
	logf(T("استخراج: %s", "Extract: %s"), "License.txt")
	os.WriteFile(filepath.Join(dir, "License.txt"), []byte("\ufeff"+strings.ReplaceAll(licenseText(), "\n", "\r\n")), 0644)

	self, _ := os.Executable()
	un := filepath.Join(dir, "Uninstall.exe")
	if b, err := os.ReadFile(self); err == nil {
		if !strings.EqualFold(self, un) {
			writeFileRetry(un, b)
		}
		logf(T("تم إنشاء برنامج الإزالة: %s", "Created uninstaller: %s"), un)
	}
	setProgress(55)

	// settings location
	if !opts.Portable {
		local := filepath.Join(dir, "settings.json")
		if _, err := os.Stat(local); err == nil {
			dst := filepath.Join(os.Getenv("APPDATA"), "ShalabiSearch", "settings.json")
			os.MkdirAll(filepath.Dir(dst), 0755)
			if _, err := os.Stat(dst); err != nil {
				os.Rename(local, dst)
			} else {
				os.Remove(local)
			}
			os.Remove(filepath.Join(dir, "index.db"))
		}
	}
	args := []string{"-install-options"}
	if opts.Portable {
		args = append(args, "-portable")
	}
	args = append(args, fmt.Sprintf("-run-as-admin=%d", b2u(opts.RunAsAdmin)),
		fmt.Sprintf("-startup=%d", b2u(opts.Startup)), fmt.Sprintf("-context-menu=%d", b2u(opts.ContextMenu)))
	logf(T("تطبيق خيارات التثبيت...", "Applying install options..."))
	if opts.Startup {
		logf(T("التشغيل عند بدء النظام: نعم", "Run on system startup: yes"))
	}
	if opts.ContextMenu {
		logf(T("تثبيت قوائم المجلدات في المستكشف", "Installing folder context menus"))
	}
	if err := hidden(exe, args...); err != nil {
		logf(T("تحذير: %v", "Warning: %v"), err)
	}
	setProgress(70)

	// shortcuts
	removeShortcuts(prev)
	var startDir, deskLnk, qlLnk string
	if opts.StartMenu {
		startDir = filepath.Join(folderPath(0x17), pname()) // CSIDL_COMMON_PROGRAMS
		os.MkdirAll(startDir, 0755)
		l := filepath.Join(startDir, pname()+".lnk")
		logf(T("إنشاء اختصار: %s", "Create shortcut: %s"), l)
		if err := createShortcut(l, exe, "", T("بحث فوري عن الملفات والمجلدات", "Instant file and folder search")); err != nil {
			logf(T("تحذير: %v", "Warning: %v"), err)
		}
		l2 := filepath.Join(startDir, T("إزالة شلبي سيرش", "Uninstall Shalabi Search")+".lnk")
		logf(T("إنشاء اختصار: %s", "Create shortcut: %s"), l2)
		createShortcut(l2, un, "", T("إزالة شلبي سيرش", "Uninstall Shalabi Search"))
	}
	if opts.Desktop {
		deskLnk = filepath.Join(folderPath(0x10), pname()+".lnk") // CSIDL_DESKTOPDIRECTORY
		logf(T("إنشاء اختصار: %s", "Create shortcut: %s"), deskLnk)
		if err := createShortcut(deskLnk, exe, "", pname()); err != nil {
			logf(T("تحذير: %v", "Warning: %v"), err)
		}
	}
	if opts.QuickLaunch {
		ql := filepath.Join(folderPath(0x1A), `Microsoft\Internet Explorer\Quick Launch`)
		os.MkdirAll(ql, 0755)
		qlLnk = filepath.Join(ql, pname()+".lnk")
		logf(T("إنشاء اختصار: %s", "Create shortcut: %s"), qlLnk)
		createShortcut(qlLnk, exe, "", pname())
	}
	setProgress(85)

	// Add/Remove Programs entry
	logf(T("التسجيل في قائمة البرامج المثبتة", "Registering in installed programs"))
	h := regOpen(hklm, uninstKey, keyAll, true)
	if h != 0 {
		regSetStr(h, "DisplayName", "شلبي سيرش - Shalabi Search")
		regSetStr(h, "DisplayVersion", version)
		regSetStr(h, "Publisher", "Shalabi")
		regSetStr(h, "DisplayIcon", exe+",0")
		regSetStr(h, "InstallLocation", dir)
		regSetStr(h, "UninstallString", `"`+un+`"`)
		regSetStr(h, "QuietUninstallString", `"`+un+`" /S`)
		regSetStr(h, "StartMenuFolder", startDir)
		regSetStr(h, "DesktopShortcut", deskLnk)
		regSetStr(h, "QuickLaunchShortcut", qlLnk)
		regSetDword(h, "EstimatedSize", uint32((len(payloadExe)*2)/1024))
		regSetDword(h, "NoModify", 1)
		regSetDword(h, "NoRepair", 1)
		regSetDword(h, "InstallLanguageEnglish", uint32(lang))
		regSetDword(h, "Portable", b2u(opts.Portable))
		regSetDword(h, "RunAsAdmin", b2u(opts.RunAsAdmin))
		regSetDword(h, "RunOnStartup", b2u(opts.Startup))
		regSetDword(h, "FolderContextMenu", b2u(opts.ContextMenu))
		regSetDword(h, "StartMenuShortcuts", b2u(opts.StartMenu))
		regSetDword(h, "DesktopShortcutOn", b2u(opts.Desktop))
		regSetDword(h, "QuickLaunchShortcutOn", b2u(opts.QuickLaunch))
		call(pRegCloseKey, h)
	}
	setProgress(100)
	logf(T("اكتمل", "Completed"))
	return nil
}

func readPreviousKeepLang() prevInstall {
	l := lang
	o := opts
	p := readPrevious()
	lang, opts = l, o
	return p
}

func doUninstall() error {
	prev := readPreviousKeepLang()
	dir := opts.Dir
	setProgress(10)
	exe := filepath.Join(dir, "ShalabiSearch.exe")
	logf(T("إغلاق شلبي سيرش إن كان يعمل...", "Closing Shalabi Search if running..."))
	if _, err := os.Stat(exe); err == nil {
		logf(T("إزالة التشغيل التلقائي وقوائم المجلدات", "Removing startup task and folder context menus"))
		hidden(exe, "-uninstall-options")
	}
	closeRunningApp()
	setProgress(35)
	removeShortcuts(prev)
	logf(T("حذف الاختصارات", "Deleting shortcuts"))
	setProgress(50)
	for _, f := range []string{"ShalabiSearch.exe", "License.txt", "Uninstall.exe"} {
		p := filepath.Join(dir, f)
		logf(T("حذف: %s", "Delete file: %s"), p)
		for i := 0; i < 20; i++ {
			if err := os.Remove(p); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	if opts.RemoveData {
		logf(T("حذف الإعدادات والفهرس المحفوظ", "Deleting settings and saved index"))
		os.Remove(filepath.Join(dir, "settings.json"))
		os.Remove(filepath.Join(dir, "settings.json.tmp"))
		os.Remove(filepath.Join(dir, "index.db"))
		if d := os.Getenv("APPDATA"); d != "" {
			os.RemoveAll(filepath.Join(d, "ShalabiSearch"))
		}
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			os.RemoveAll(filepath.Join(d, "ShalabiSearch"))
		}
	}
	setProgress(80)
	if err := os.Remove(dir); err == nil {
		logf(T("حذف المجلد: %s", "Remove folder: %s"), dir)
	}
	call(pRegDeleteTreeW, hklm, uintptr(unsafe.Pointer(wstr(uninstKey))))
	logf(T("إزالة التسجيل من قائمة البرامج المثبتة", "Removing from installed programs"))
	if self, err := os.Executable(); err == nil {
		call(pMoveFileExW, uintptr(unsafe.Pointer(wstr(self))), 0, 4) // delete this temp copy at reboot
	}
	setProgress(100)
	logf(T("اكتمل", "Completed"))
	return nil
}

// ---------------- license ----------------

func licenseText() string {
	if lang == 1 {
		return `Shalabi Search License Agreement

Copyright (c) 2026 Shalabi. All rights reserved.

Permission is granted, free of charge, to any person who obtains a copy of this software to use it on personal or work computers.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY OR FITNESS FOR A PARTICULAR PURPOSE. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY ARISING FROM THE USE OF THE SOFTWARE.

Shalabi Search reads the names of files and folders on your drives to build its search index. The index is stored only on your computer. The program does not send any data over the internet.`
	}
	return `اتفاقية ترخيص شلبي سيرش

حقوق النشر © 2026 شلبي. جميع الحقوق محفوظة.

يُمنح الإذن مجاناً لأي شخص يحصل على نسخة من هذا البرنامج باستخدامه على أجهزته الشخصية أو أجهزة العمل.

يُقدَّم البرنامج "كما هو" دون أي ضمان من أي نوع، صريحاً كان أو ضمنياً، بما في ذلك ضمانات القابلية للتسويق أو الملاءمة لغرض معين. لا يتحمل المؤلف أي مسؤولية عن أي مطالبة أو أضرار أو التزامات أخرى تنشأ عن استخدام البرنامج.

يقرأ شلبي سيرش أسماء الملفات والمجلدات على أقراصك لإنشاء فهرس البحث، ويُحفظ هذا الفهرس على جهازك فقط. لا يرسل البرنامج أي بيانات عبر الإنترنت.`
}
