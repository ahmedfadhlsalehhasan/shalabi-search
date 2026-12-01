//go:build windows

package main

import (
	"syscall"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	pRegisterClassExW            = user32.NewProc("RegisterClassExW")
	pCreateWindowExW             = user32.NewProc("CreateWindowExW")
	pDefWindowProcW              = user32.NewProc("DefWindowProcW")
	pGetMessageW                 = user32.NewProc("GetMessageW")
	pTranslateMessage            = user32.NewProc("TranslateMessage")
	pDispatchMessageW            = user32.NewProc("DispatchMessageW")
	pPostQuitMessage             = user32.NewProc("PostQuitMessage")
	pPostMessageW                = user32.NewProc("PostMessageW")
	pSendMessageW                = user32.NewProc("SendMessageW")
	pShowWindow                  = user32.NewProc("ShowWindow")
	pUpdateWindow                = user32.NewProc("UpdateWindow")
	pMoveWindow                  = user32.NewProc("MoveWindow")
	pGetClientRect               = user32.NewProc("GetClientRect")
	pGetWindowRect               = user32.NewProc("GetWindowRect")
	pSetFocus                    = user32.NewProc("SetFocus")
	pGetFocus                    = user32.NewProc("GetFocus")
	pGetWindowTextW              = user32.NewProc("GetWindowTextW")
	pGetWindowTextLengthW        = user32.NewProc("GetWindowTextLengthW")
	pSetWindowTextW              = user32.NewProc("SetWindowTextW")
	pLoadCursorW                 = user32.NewProc("LoadCursorW")
	pCreateMenu                  = user32.NewProc("CreateMenu")
	pCreatePopupMenu             = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                 = user32.NewProc("AppendMenuW")
	pSetMenu                     = user32.NewProc("SetMenu")
	pTrackPopupMenu              = user32.NewProc("TrackPopupMenu")
	pDestroyMenu                 = user32.NewProc("DestroyMenu")
	pGetCursorPos                = user32.NewProc("GetCursorPos")
	pMessageBoxW                 = user32.NewProc("MessageBoxW")
	pSetTimer                    = user32.NewProc("SetTimer")
	pKillTimer                   = user32.NewProc("KillTimer")
	pGetKeyState                 = user32.NewProc("GetKeyState")
	pInvalidateRect              = user32.NewProc("InvalidateRect")
	pSetProcessDPIAware          = user32.NewProc("SetProcessDPIAware")
	pGetDC                       = user32.NewProc("GetDC")
	pReleaseDC                   = user32.NewProc("ReleaseDC")
	pOpenClipboard               = user32.NewProc("OpenClipboard")
	pEmptyClipboard              = user32.NewProc("EmptyClipboard")
	pSetClipboardData            = user32.NewProc("SetClipboardData")
	pCloseClipboard              = user32.NewProc("CloseClipboard")
	pCreateIconIndirect          = user32.NewProc("CreateIconIndirect")
	pDestroyWindow               = user32.NewProc("DestroyWindow")
	pRegisterHotKey              = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey            = user32.NewProc("UnregisterHotKey")
	pSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow         = user32.NewProc("GetForegroundWindow")
	pIsWindowVisible             = user32.NewProc("IsWindowVisible")
	pIsIconic                    = user32.NewProc("IsIconic")
	pIsZoomed                    = user32.NewProc("IsZoomed")
	pSetWindowPos                = user32.NewProc("SetWindowPos")
	pFindWindowW                 = user32.NewProc("FindWindowW")
	pEnableWindow                = user32.NewProc("EnableWindow")
	pIsDialogMessageW            = user32.NewProc("IsDialogMessageW")
	pIsChild                     = user32.NewProc("IsChild")
	pDrawMenuBar                 = user32.NewProc("DrawMenuBar")
	pLoadImageW                  = user32.NewProc("LoadImageW")
	pGetSystemMetrics            = user32.NewProc("GetSystemMetrics")
	pGetSysColorBrush            = user32.NewProc("GetSysColorBrush")
	pRegisterWindowMessageW      = user32.NewProc("RegisterWindowMessageW")
	pChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
	pSetWindowLongPtrW           = user32.NewProc("SetWindowLongPtrW")
	pGetWindowLongPtrW           = user32.NewProc("GetWindowLongPtrW")

	pGetLogicalDrives      = kernel32.NewProc("GetLogicalDrives")
	pGetDriveTypeW         = kernel32.NewProc("GetDriveTypeW")
	pGetVolumeInformationW = kernel32.NewProc("GetVolumeInformationW")
	pGlobalAlloc           = kernel32.NewProc("GlobalAlloc")
	pGlobalLock            = kernel32.NewProc("GlobalLock")
	pGlobalUnlock          = kernel32.NewProc("GlobalUnlock")
	pCreateActCtxW         = kernel32.NewProc("CreateActCtxW")
	pActivateActCtx        = kernel32.NewProc("ActivateActCtx")
	pGetModuleHandleW      = kernel32.NewProc("GetModuleHandleW")

	pInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")

	pShellExecuteW    = shell32.NewProc("ShellExecuteW")
	pShellExecuteExW  = shell32.NewProc("ShellExecuteExW")
	pSHGetFileInfoW   = shell32.NewProc("SHGetFileInfoW")
	pShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	pSHFileOperationW = shell32.NewProc("SHFileOperationW")

	comdlg32          = syscall.NewLazyDLL("comdlg32.dll")
	pGetSaveFileNameW = comdlg32.NewProc("GetSaveFileNameW")
	pIsUserAnAdmin    = shell32.NewProc("IsUserAnAdmin")

	pCreateFontW      = gdi32.NewProc("CreateFontW")
	pGetDeviceCaps    = gdi32.NewProc("GetDeviceCaps")
	pCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	pCreateBitmap     = gdi32.NewProc("CreateBitmap")

	pCoInitializeEx = ole32.NewProc("CoInitializeEx")
)

// call invokes a Win32 procedure. The directive keeps pointer arguments
// alive and on the heap for the duration of the call.
//
//go:uintptrescapes
func call(p *syscall.LazyProc, a ...uintptr) uintptr {
	r, _, _ := p.Call(a...)
	return r
}

func wstr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		p, _ = syscall.UTF16PtrFromString("")
	}
	return p
}

const (
	WS_OVERLAPPEDWINDOW = 0x00CF0000
	WS_VISIBLE          = 0x10000000
	WS_CHILD            = 0x40000000
	WS_TABSTOP          = 0x00010000
	WS_CLIPCHILDREN     = 0x02000000
	WS_EX_CLIENTEDGE    = 0x00000200
	ES_AUTOHSCROLL      = 0x0080
	CW_USEDEFAULT       = 0x80000000

	WM_CREATE     = 0x0001
	WM_DESTROY    = 0x0002
	WM_SIZE       = 0x0005
	WM_SETFOCUS   = 0x0007
	WM_CLOSE      = 0x0010
	WM_SETFONT    = 0x0030
	WM_NOTIFY     = 0x004E
	WM_SETICON    = 0x0080
	WM_KEYDOWN    = 0x0100
	WM_CHAR       = 0x0102
	WM_SYSKEYDOWN = 0x0104
	WM_COMMAND    = 0x0111
	WM_TIMER      = 0x0113
	WM_APP        = 0x8000

	EN_CHANGE       = 0x0300
	EM_SETSEL       = 0x00B1
	EM_SETCUEBANNER = 0x1501

	LVM_FIRST                    = 0x1000
	LVM_SETIMAGELIST             = LVM_FIRST + 3
	LVM_GETNEXTITEM              = LVM_FIRST + 12
	LVM_ENSUREVISIBLE            = LVM_FIRST + 19
	LVM_GETHEADER                = LVM_FIRST + 31
	LVM_SETITEMSTATE             = LVM_FIRST + 43
	LVM_SETITEMCOUNT             = LVM_FIRST + 47
	LVM_SETEXTENDEDLISTVIEWSTYLE = LVM_FIRST + 54
	LVM_INSERTCOLUMNW            = LVM_FIRST + 97

	LVS_REPORT          = 0x0001
	LVS_SHOWSELALWAYS   = 0x0008
	LVS_SHAREIMAGELISTS = 0x0040
	LVS_OWNERDATA       = 0x1000

	LVS_EX_FULLROWSELECT = 0x00000020
	LVS_EX_DOUBLEBUFFER  = 0x00010000
	LVS_EX_LABELTIP      = 0x00004000

	LVSICF_NOSCROLL = 0x2

	LVCF_FMT     = 0x1
	LVCF_WIDTH   = 0x2
	LVCF_TEXT    = 0x4
	LVCF_SUBITEM = 0x8
	LVCFMT_LEFT  = 0x0
	LVCFMT_RIGHT = 0x1

	LVIF_TEXT     = 0x1
	LVIF_IMAGE    = 0x2
	LVIS_FOCUSED  = 0x1
	LVIS_SELECTED = 0x2
	LVNI_SELECTED = 0x2
	LVNI_FOCUSED  = 0x1
	LVSIL_SMALL   = 1

	HDM_FIRST    = 0x1200
	HDM_GETITEMW = HDM_FIRST + 11
	HDM_SETITEMW = HDM_FIRST + 12
	HDI_FORMAT   = 0x4
	HDF_SORTUP   = 0x0400
	HDF_SORTDOWN = 0x0200

	SB_SETTEXTW = 0x040B

	MF_STRING    = 0x0
	MF_POPUP     = 0x10
	MF_SEPARATOR = 0x800
	MF_GRAYED    = 0x1

	TPM_RIGHTBUTTON = 0x2
	TPM_RETURNCMD   = 0x100

	SW_SHOWNORMAL = 1
	SW_SHOW       = 5

	VK_RETURN  = 0x0D
	VK_ESCAPE  = 0x1B
	VK_UP      = 0x26
	VK_DOWN    = 0x28
	VK_F5      = 0x74
	VK_CONTROL = 0x11

	MB_OK              = 0x0
	MB_ICONINFORMATION = 0x40
	MB_RTLREADING      = 0x00100000
	MB_RIGHT           = 0x00080000

	SHGFI_SYSICONINDEX      = 0x4000
	SHGFI_SMALLICON         = 0x1
	SHGFI_USEFILEATTRIBUTES = 0x10

	FILE_ATTRIBUTE_DIRECTORY = 0x10
	FILE_ATTRIBUTE_NORMAL    = 0x80
	FILE_ATTRIBUTE_REPARSE   = 0x400

	CF_UNICODETEXT = 13
	GMEM_MOVEABLE  = 0x2
)

// notification codes (as uint32 values of negative ints)
var (
	NM_DBLCLK          = uint32(0xFFFFFFFD) // -3
	NM_RCLICK          = uint32(0xFFFFFFFB) // -5
	LVN_COLUMNCLICK    = uint32(0xFFFFFF94) // -108
	LVN_GETDISPINFOW   = uint32(0xFFFFFF4F) // -177
	LVN_ODFINDITEMW    = uint32(0xFFFFFF4D) // -179
	NM_CUSTOMDRAW      = uint32(0xFFFFFFF4) // -12
	LVN_ITEMCHANGED    = uint32(0xFFFFFF9B) // -101
	LVN_ODSTATECHANGED = uint32(0xFFFFFF8D) // -115
	TCN_SELCHANGE      = uint32(0xFFFFFDD9) // -551
)

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type COPYDATASTRUCT struct {
	DwData uintptr
	CbData uint32
	LpData uintptr
}

type TCITEMW struct {
	Mask        uint32
	DwState     uint32
	DwStateMask uint32
	PszText     *uint16
	CchTextMax  int32
	IImage      int32
	LParam      uintptr
}

type OPENFILENAMEW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

type SHFILEOPSTRUCTW struct {
	Hwnd                  uintptr
	WFunc                 uint32
	PFrom                 *uint16
	PTo                   *uint16
	FFlags                uint16
	FAnyOperationsAborted int32
	HNameMappings         uintptr
	LpszProgressTitle     *uint16
}

type NMLVCUSTOMDRAW struct {
	Hdr        NMHDR
	DrawStage  uint32
	Hdc        uintptr
	Rc         RECT
	ItemSpec   uintptr
	ItemState  uint32
	ItemlParam uintptr
	ClrText    uint32
	ClrTextBk  uint32
	ISubItem   int32
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type POINT struct{ X, Y int32 }

type MSG struct {
	Hwnd     uintptr
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       POINT
	LPrivate uint32
}

type RECT struct{ Left, Top, Right, Bottom int32 }

type NMHDR struct {
	HwndFrom uintptr
	IdFrom   uintptr
	Code     uint32
}

type LVCOLUMNW struct {
	Mask       uint32
	Fmt        int32
	Cx         int32
	PszText    *uint16
	CchTextMax int32
	ISubItem   int32
	IImage     int32
	IOrder     int32
	CxMin      int32
	CxDefault  int32
	CxIdeal    int32
}

type LVITEMW struct {
	Mask       uint32
	IItem      int32
	ISubItem   int32
	State      uint32
	StateMask  uint32
	PszText    *uint16
	CchTextMax int32
	IImage     int32
	LParam     uintptr
	IIndent    int32
	IGroupId   int32
	CColumns   uint32
	PuColumns  *uint32
	PiColFmt   *int32
	IGroup     int32
}

type NMLVDISPINFOW struct {
	Hdr  NMHDR
	Item LVITEMW
}

type NMLISTVIEW struct {
	Hdr      NMHDR
	IItem    int32
	ISubItem int32
}

type HDITEMW struct {
	Mask       uint32
	Cxy        int32
	PszText    *uint16
	Hbm        uintptr
	CchTextMax int32
	Fmt        int32
	LParam     uintptr
	IImage     int32
	IOrder     int32
	Type       uint32
	PvFilter   uintptr
	State      uint32
}

type SHFILEINFOW struct {
	HIcon         uintptr
	IIcon         int32
	DwAttributes  uint32
	SzDisplayName [260]uint16
	SzTypeName    [80]uint16
}

type INITCOMMONCONTROLSEX struct {
	DwSize uint32
	DwICC  uint32
}

type ACTCTXW struct {
	CbSize                 uint32
	DwFlags                uint32
	LpSource               *uint16
	WProcessorArchitecture uint16
	WLangId                uint16
	LpAssemblyDirectory    *uint16
	LpResourceName         *uint16
	LpApplicationName      *uint16
	HModule                uintptr
}

type SHELLEXECUTEINFOW struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     uintptr
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type ICONINFO struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

//go:uintptrescapes
func sendMsg(h uintptr, msg uint32, w, l uintptr) uintptr {
	return call(pSendMessageW, h, uintptr(msg), w, l)
}
