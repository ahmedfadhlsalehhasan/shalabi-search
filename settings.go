//go:build windows && !installer

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

type Bookmark struct {
	Name     string
	Query    string
	Filter   int
	SortCol  int
	SortDesc bool
	Opts     SearchOptions
}

type Settings struct {
	// General
	StartWithWindows bool
	TrayIcon         bool
	CloseToTray      bool
	MinimizeToTray   bool
	SingleClickTray  bool
	Hotkey           int // 0 off, see hotkeyDefs
	ExplorerMenu     bool
	SaveDB           bool
	FocusOnActivate  bool
	CloseAfterOpen   bool
	RunAsAdmin       bool

	// Search
	SearchAsYouType bool
	MatchCase       bool
	WholeWord       bool
	MatchPath       bool
	MatchDiacritics bool
	NormArabic      bool
	Regex           bool
	SelectOnClick   bool
	HistoryEnabled  bool
	History         []string
	Bookmarks       []Bookmark

	// Results
	HideEmpty      bool
	ClearSelection bool
	DblClickPath   bool
	GridLines      bool
	AltRows        bool
	FullRowSelect  bool
	Tooltips       bool
	QuotePaths     bool
	SelectionSize  bool
	SizeFormat     int // 0 auto, 1 KB, 2 bytes
	RunHistory     bool
	Runs           map[string]int

	// View
	Columns      []int
	ColWidths    map[int]int32
	SortCol      int
	SortDesc     bool
	FontSize     int // 0..3
	ShowFilter   bool
	ShowStatus   bool
	ShowPreview  bool
	PreviewWidth int32
	AlwaysOnTop  bool
	Filter       int
	WinX, WinY   int32
	WinW, WinH   int32
	Maximized    bool

	// Indexes
	ExcludedDrives []string
	ExtraFolders   []string
	RescanMinutes  int
	Monitor        bool
	ExcludeHidden  bool
	ExcludeSystem  bool
	ExcludeFolders []string
	ExcludeFiles   string
}

var hotkeyDefs = []struct {
	name string
	mod  uintptr
	vk   uintptr
}{
	{"معطّل", 0, 0},
	{"Ctrl+Alt+F", 0x2 | 0x1, 'F'},
	{"Ctrl+Shift+F", 0x2 | 0x4, 'F'},
	{"Ctrl+Alt+Space", 0x2 | 0x1, 0x20},
	{"Win+Shift+F", 0x8 | 0x4, 'F'},
	{"Ctrl+`", 0x2, 0xC0},
}

func defaultSettings() *Settings {
	return &Settings{
		TrayIcon:        true,
		RunAsAdmin:      true,
		SaveDB:          true,
		FocusOnActivate: true,
		SearchAsYouType: true,
		NormArabic:      true,
		HistoryEnabled:  true,
		ClearSelection:  true,
		DblClickPath:    true,
		FullRowSelect:   true,
		Tooltips:        true,
		SelectionSize:   true,
		RunHistory:      true,
		Columns:         []int{colName, colPath, colSize, colModified},
		ColWidths:       map[int]int32{},
		ShowFilter:      true,
		ShowStatus:      true,
		FontSize:        1,
		Monitor:         true,
		ExcludeFiles:    "",
		Runs:            map[string]int{},
	}
}

var forcePortable bool

var pGetCurrentPackageFullName = kernel32.NewProc("GetCurrentPackageFullName")

// isPackaged reports whether the program runs as an MSIX package (Microsoft Store).
var packagedState int // 0 unknown, 1 no, 2 yes

func isPackaged() bool {
	if packagedState == 0 {
		packagedState = 1
		if pGetCurrentPackageFullName.Find() == nil {
			var n uint32
			if call(pGetCurrentPackageFullName, uintptr(unsafe.Pointer(&n)), 0) != 15700 { // APPMODEL_ERROR_NO_PACKAGE
				packagedState = 2
			}
		}
	}
	return packagedState == 2
}

// exeDir returns the program folder.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

// portable mode: settings.json lives next to the program.
func isPortable() bool {
	if isPackaged() {
		return false
	}
	if forcePortable {
		return true
	}
	d := exeDir()
	if d == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d, "settings.json"))
	return err == nil
}

func appDir() string {
	if isPortable() {
		return exeDir()
	}
	d := os.Getenv("APPDATA")
	if d == "" {
		d = os.TempDir()
	}
	d = filepath.Join(d, "ShalabiSearch")
	os.MkdirAll(d, 0755)
	return d
}

func dbPath() string {
	if isPortable() {
		return filepath.Join(exeDir(), "index.db")
	}
	d := os.Getenv("LOCALAPPDATA")
	if d == "" {
		return filepath.Join(appDir(), "index.db")
	}
	d = filepath.Join(d, "ShalabiSearch")
	os.MkdirAll(d, 0755)
	return filepath.Join(d, "index.db")
}

func loadSettings() *Settings {
	s := defaultSettings()
	if b, err := os.ReadFile(filepath.Join(appDir(), "settings.json")); err == nil {
		json.Unmarshal(b, s)
	} else if isPackaged() {
		// Store version: do not ask for administrator rights at start-up unless the user opts in
		s.RunAsAdmin = false
	}
	if isPackaged() {
		s.StartWithWindows, s.ExplorerMenu = false, false
	}
	if s.ColWidths == nil {
		s.ColWidths = map[int]int32{}
	}
	if s.Runs == nil {
		s.Runs = map[string]int{}
	}
	// name column always first
	cols := []int{colName}
	for _, c := range s.Columns {
		if c > colName && c < colCount && !containsInt(cols, c) {
			cols = append(cols, c)
		}
	}
	s.Columns = cols
	if s.Hotkey < 0 || s.Hotkey >= len(hotkeyDefs) {
		s.Hotkey = 0
	}
	if s.Filter < 0 || s.Filter >= len(filterDefs) {
		s.Filter = 0
	}
	if s.SortCol < 0 || s.SortCol >= colCount {
		s.SortCol = colName
	}
	return s
}

func (s *Settings) save() {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	p := filepath.Join(appDir(), "settings.json")
	if os.WriteFile(p+".tmp", b, 0644) == nil {
		os.Remove(p)
		os.Rename(p+".tmp", p)
	}
}

func (s *Settings) clone() *Settings {
	b, _ := json.Marshal(s)
	c := defaultSettings()
	json.Unmarshal(b, c)
	return c
}

func (s *Settings) searchOptions() SearchOptions {
	return SearchOptions{Case: s.MatchCase, WholeWord: s.WholeWord, Path: s.MatchPath,
		Diacritics: s.MatchDiacritics, NormArabic: s.NormArabic, Regex: s.Regex, Filter: s.Filter}
}

func (s *Settings) indexOptions(admin bool) IndexOptions {
	o := IndexOptions{Admin: admin, ExcludeHidden: s.ExcludeHidden, ExcludeSystem: s.ExcludeSystem,
		Monitor: s.Monitor, ExcludedDrives: map[string]bool{}, ExcludeFolders: map[string]bool{}}
	for _, d := range s.ExcludedDrives {
		o.ExcludedDrives[strings.ToUpper(d)] = true
	}
	for _, f := range s.ExtraFolders {
		if f = strings.TrimSpace(f); f != "" {
			o.ExtraFolders = append(o.ExtraFolders, f)
		}
	}
	for _, f := range s.ExcludeFolders {
		f = strings.TrimRight(strings.TrimSpace(strings.ReplaceAll(f, "/", `\`)), `\`)
		if f != "" {
			o.ExcludeFolders[strings.ToLower(f)] = true
		}
	}
	for _, p := range splitList(s.ExcludeFiles) {
		o.ExcludeFiles = append(o.ExcludeFiles, strings.ToLower(p))
	}
	return o
}

func (s *Settings) indexKey() string {
	o := s.indexOptions(false)
	b, _ := json.Marshal(o)
	return string(b) + strings.Join(s.ExtraFolders, "|")
}

func (s *Settings) addHistory(q string) {
	q = strings.TrimSpace(q)
	if !s.HistoryEnabled || q == "" {
		return
	}
	h := []string{q}
	for _, x := range s.History {
		if x != q && len(h) < 30 {
			h = append(h, x)
		}
	}
	s.History = h
}

func containsInt(a []int, v int) bool {
	for _, x := range a {
		if x == v {
			return true
		}
	}
	return false
}

// ---------------- registry helpers (Explorer context menu) ----------------

var (
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	pRegCreateKeyExW = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueExW  = advapi32.NewProc("RegSetValueExW")
	pRegDeleteTreeW  = advapi32.NewProc("RegDeleteTreeW")
	pRegCloseKey     = advapi32.NewProc("RegCloseKey")
)

const hkcu = 0x80000001

func regSet(key, name, value string) {
	var h uintptr
	r := call(pRegCreateKeyExW, hkcu, uintptr(unsafe.Pointer(wstr(key))), 0, 0, 0, 0x20006, 0,
		uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return
	}
	u := utf16.Encode([]rune(value + "\x00"))
	var np uintptr
	if name != "" {
		np = uintptr(unsafe.Pointer(wstr(name)))
	}
	call(pRegSetValueExW, h, np, 0, 1, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
	call(pRegCloseKey, h)
}

func regDeleteTree(key string) {
	call(pRegDeleteTreeW, hkcu, uintptr(unsafe.Pointer(wstr(key))))
}

var menuKeys = []struct{ key, arg string }{
	{`Software\Classes\Directory\shell\ShalabiSearch`, `%1`},
	{`Software\Classes\Directory\Background\shell\ShalabiSearch`, `%V`},
	{`Software\Classes\Drive\shell\ShalabiSearch`, `%1`},
}

func setExplorerMenu(on bool) {
	exe, _ := os.Executable()
	for _, k := range menuKeys {
		if !on {
			regDeleteTree(k.key)
			continue
		}
		regSet(k.key, "", "البحث بشلبي سيرش...")
		regSet(k.key, "Icon", exe+",0")
		regSet(k.key+`\command`, "", `"`+exe+`" -path "`+k.arg+`"`)
	}
}

// ---------------- start with Windows (scheduled task, runs elevated) ----------------

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func hiddenCmd(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c.Run()
}

func setStartup(on bool) error {
	level := "LeastPrivilege"
	if settings == nil || settings.RunAsAdmin {
		level = "HighestAvailable"
	}
	if !on {
		hiddenCmd("schtasks", "/Delete", "/F", "/TN", "ShalabiSearch")
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	user := os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	xml := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Shalabi Search</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>` + xmlEscape(user) + `</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>` + xmlEscape(user) + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>` + level + `</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author"><Exec><Command>` + xmlEscape(exe) + `</Command><Arguments>-startup</Arguments></Exec></Actions>
</Task>`
	u := utf16.Encode([]rune(xml))
	b := make([]byte, 2+len(u)*2)
	b[0], b[1] = 0xFF, 0xFE
	for i, c := range u {
		b[2+2*i] = byte(c)
		b[3+2*i] = byte(c >> 8)
	}
	p := filepath.Join(appDir(), "startup-task.xml")
	if err := os.WriteFile(p, b, 0644); err != nil {
		return err
	}
	defer os.Remove(p)
	return hiddenCmd("schtasks", "/Create", "/F", "/TN", "ShalabiSearch", "/XML", p)
}
