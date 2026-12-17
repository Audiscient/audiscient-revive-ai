//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var user32 = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var shell = syscall.NewLazyDLL("shell32.dll")
var ole = syscall.NewLazyDLL("ole32.dll")
var comctl = syscall.NewLazyDLL("comctl32.dll")
var ux = syscall.NewLazyDLL("uxtheme.dll")
var (
	createWindow     = user32.NewProc("CreateWindowExW")
	registerClass    = user32.NewProc("RegisterClassExW")
	defWindow        = user32.NewProc("DefWindowProcW")
	showWindow       = user32.NewProc("ShowWindow")
	updateWindow     = user32.NewProc("UpdateWindow")
	getMessage       = user32.NewProc("GetMessageW")
	translateMessage = user32.NewProc("TranslateMessage")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	postQuit         = user32.NewProc("PostQuitMessage")
	postMessage      = user32.NewProc("PostMessageW")
	sendMessage      = user32.NewProc("SendMessageW")
	setWindowText    = user32.NewProc("SetWindowTextW")
	getWindowText    = user32.NewProc("GetWindowTextW")
	getTextLength    = user32.NewProc("GetWindowTextLengthW")
	moveWindow       = user32.NewProc("MoveWindow")
	enableWindow     = user32.NewProc("EnableWindow")
	getClientRect    = user32.NewProc("GetClientRect")
	messageBox       = user32.NewProc("MessageBoxW")
	loadCursor       = user32.NewProc("LoadCursorW")
	loadIcon         = user32.NewProc("LoadIconW")
	destroyWindow    = user32.NewProc("DestroyWindow")
	setFocus         = user32.NewProc("SetFocus")
	invalidateRect   = user32.NewProc("InvalidateRect")
	isDialogMessage  = user32.NewProc("IsDialogMessageW")
	createFont       = gdi.NewProc("CreateFontW")
	createBrush      = gdi.NewProc("CreateSolidBrush")
	setTextColor     = gdi.NewProc("SetTextColor")
	setBkColor       = gdi.NewProc("SetBkColor")
	setBkMode        = gdi.NewProc("SetBkMode")
	deleteObject     = gdi.NewProc("DeleteObject")
)

const (
	wmCreate          = 1
	wmDestroy         = 2
	wmSize            = 5
	wmClose           = 0x10
	wmGetMinMax       = 0x24
	wmCommand         = 0x111
	wmNotify          = 0x4e
	wmCtlColorStatic  = 0x138
	wmCtlColorEdit    = 0x133
	wmAppEvent        = 0x8001
	wmAppSelection    = 0x8002
	wmSetFont         = 0x30
	wmSetRedraw       = 0xb
	wsChild           = 0x40000000
	wsVisible         = 0x10000000
	wsTabstop         = 0x10000
	wsBorder          = 0x800000
	wsVscroll         = 0x200000
	wsClipChildren    = 0x02000000
	wsOverlapped      = 0x00cf0000
	esAutoHscroll     = 0x80
	esMultiline       = 4
	esReadOnly        = 0x800
	esAutoVscroll     = 0x40
	bsAutoCheckbox    = 3
	lvmFirst          = 0x1000
	lvmDeleteAll      = lvmFirst + 9
	lvmGetNext        = lvmFirst + 12
	lvmSetColumnWidth = lvmFirst + 30
	lvmSetItemState   = lvmFirst + 43
	lvmSetExtended    = lvmFirst + 54
	lvmInsertItem     = lvmFirst + 77
	lvmInsertColumn   = lvmFirst + 97
	lvmSetItemText    = lvmFirst + 116
	idRoot            = 101
	idOut             = 102
	idBrowseRoot      = 103
	idBrowseOut       = 104
	idScan            = 105
	idList            = 106
	idBackup          = 107
	idPreserve        = 108
	idReport          = 109
	idOpen            = 110
	idClosed          = 111
	idConfirm         = 112
	idInstall         = 113
	idIsolate         = 114
	idFind            = 115
	idView            = 116
	idReveal          = 117
	idVSCode          = 118
	idVisualStudio    = 119
	idCopyPath        = 120
	idNextPage        = 121
	idPrevPage        = 122
	idSearch          = 123
	idPass            = 124
	idDefer           = 125
	idConfirmIssue    = 126
	idUndo            = 127
	idVerify          = 128
	idRecover         = 129
	idRestore         = 130
	idBackupAll       = 131
	idPending         = 132
	idGuideToggle     = 133
	idGuideNext       = 134
	idGuideMore       = 135
	idGuideNextIssue  = 136
	idGuidePrepared   = 137
	idGuideUndo       = 138
)

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }
type minmax struct{ Reserved, MaxSize, MaxPosition, MinTrackSize, MaxTrackSize point }
type wndClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	IconSm                             uintptr
}
type msg struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
	Private        uint32
}
type nmhdr struct {
	HwndFrom, IDFrom uintptr
	Code             int32
}
type listChange struct {
	Header                      nmhdr
	Item, SubItem               int32
	NewState, OldState, Changed uint32
	Pt                          point
	Param                       uintptr
}
type lvcol struct {
	Mask                                                               uint32
	Fmt, Cx                                                            int32
	Text                                                               *uint16
	TextMax, SubItem, Image, Order, MinWidth, DefaultWidth, IdealWidth int32
}
type lvitem struct {
	Mask             uint32
	Item, SubItem    int32
	State, StateMask uint32
	Text             *uint16
	TextMax, Image   int32
	Param            uintptr
	Indent, GroupID  int32
	Columns          uint32
	Cols             *uint32
	ColFmt           *int32
	Group            int32
}
type browseInfo struct {
	Owner, Root     uintptr
	Display, Title  *uint16
	Flags           uint32
	Callback, Param uintptr
	Image           int32
}
type commonInit struct{ Size, Classes uint32 }
type event struct {
	kind, label, path string
	scan              ScanResult
	preserved         Preservation
	err               error
	view              *textView
	editor            string
	editorID          int
	source            Finding
	discovery         Discovery
	discoveryID       uint64
	auto              bool
	copies            CopySearch
	plan              GuidedPlan
	guideKey          string
	salvage           SalvageResult
	salvageMode       int
	projectCopy       ProjectCopyPlan
	chats             ChatResults
	workflow          *workflowResult
	updates           []checkNotice
	exported          *exportReceipt
	gpt               *gptLibrary
}

var events = make(chan event, 128)
var ui struct {
	hwnd, inst                                                uintptr
	dpi                                                       int
	busy, ready, hasScan                                      bool
	controls                                                  map[int]uintptr
	labels                                                    map[string]uintptr
	muted                                                     map[uintptr]bool
	brush, white, baseFont, titleFont, sectionFont, smallFont uintptr
	scan                                                      ScanResult
	generated                                                 map[string]Generated
	lastFolder                                                string
	editors                                                   map[int]string
	indices                                                   []int
	viewer                                                    *textView
	page                                                      int
	resultPage, resultPages, matchingCount                    int
	counts                                                    map[string]int
	issues, backups                                           int
	rendering, layingOut, refreshing                          bool
	selectionPending                                          bool
	cancelScan                                                context.CancelFunc
	discoveryID                                               uint64
	cancelDiscovery                                           context.CancelFunc
	guided                                                    bool
	guideResults                                              map[string]CopySearch
	plans                                                     map[string]GuidedPlan
	cancelGuide                                               context.CancelFunc
	lastPlan                                                  *GuidedPlan
	mode                                                      int
	cancelSalvage                                             context.CancelFunc
	salvageResults                                            map[int]SalvageResult
	salvageMessages                                           map[int]string
	deepRoot, deepRelative                                    string
	projectCopyBusy                                           bool
	projectCopies                                             map[string]string
	chats                                                     chatView
	easy                                                      easyView
	prefs                                                     preferences
	support                                                   supportProfile
	prevPage                                                  int
	menu, exportMenu                                          uintptr
	ask                                                       questionView
	lastChatSample                                            string
	settingsPath, settingsDigest                              string
	exporting                                                 bool
	helpTopic, helpOffset, helpBack                           int
	helpQuery                                                 string
	savedReport                                               string
	gpt                                                       *gptLibrary
	gptView                                                   bool
	brandFont, actionFont                                     uintptr
}

func rgb(r, g, b uintptr) uintptr { return r | (g << 8) | (b << 16) }
func scale(n int) int             { return n * ui.dpi / 96 }
func px(n int) uintptr            { return uintptr(int32(scale(n))) }
func setText(h uintptr, s string) { setWindowText.Call(h, ptr(u16(s))) }
func textOf(h uintptr) string {
	n, _, _ := getTextLength.Call(h)
	if n > 65536 {
		return ""
	}
	b := make([]uint16, n+1)
	getWindowText.Call(h, uintptr(unsafe.Pointer(&b[0])), n+1)
	return syscall.UTF16ToString(b)
}
func control(class, caption string, id int, style, ex uintptr, font uintptr) uintptr {
	if class == "EDIT" {
		ex &^= 0x200
		style &^= wsBorder
	}
	if class == "SysListView32" {
		style &^= wsBorder
	}
	h, _, _ := createWindow.Call(ex, ptr(u16(class)), ptr(u16(caption)), style|wsChild|wsVisible, 0, 0, 0, 0, ui.hwnd, uintptr(id), ui.inst, 0)
	if h == 0 {
		panic("Unable to create " + class)
	}
	sendMessage.Call(h, wmSetFont, font, 1)
	if class == "BUTTON" && (style&15 == 3 || style&15 == 5) {
		themeSurface(h, 1)
	}
	if class == "EDIT" {
		ux.NewProc("SetWindowTheme").Call(h, ptr(u16("DarkMode_Explorer")), 0)
		sendMessage.Call(h, 0xd3, 3, uintptr(unit(9))|uintptr(unit(9))<<16)
	}
	if class == "msctls_progress32" {
		ux.NewProc("SetWindowTheme").Call(h, ptr(u16("")), ptr(u16("")))
		sendMessage.Call(h, 0x2001, 0, raised)
		sendMessage.Call(h, 0x409, 0, mint)
	}

	if id != 0 {
		ui.controls[id] = h
	}
	return h
}
func label(key, caption string, font uintptr, muted bool) {
	h := control("STATIC", caption, 0, 0, 0, font)
	ui.labels[key] = h
	ui.muted[h] = muted
}
func button(id int, caption string) { control("BUTTON", caption, id, wsTabstop|11, 0, ui.baseFont) }
func edit(id int, caption string) {
	control("EDIT", caption, id, wsTabstop|esAutoHscroll, 0x200, ui.baseFont)
}
func font(size, weight int) uintptr {
	h, _, _ := createFont.Call(uintptr(int32(-scale(size))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, ptr(u16("Segoe UI")))
	return h
}
func makeControls() {
	trace("creating controls")
	if ui.prefs.Format == 0 {
		ui.prefs = initialPreferences()
	}
	ui.controls = map[int]uintptr{}
	ui.labels = map[string]uintptr{}
	ui.muted = map[uintptr]bool{}
	ui.generated = map[string]Generated{}
	ui.guided = true
	ui.guideResults = map[string]CopySearch{}
	ui.plans = map[string]GuidedPlan{}
	ui.editors = map[int]string{}
	ui.baseFont = font(15, 400)
	ui.smallFont = font(13, 400)
	ui.titleFont = font(28, 700)
	ui.sectionFont = font(17, 600)
	ui.brandFont = font(21, 700)
	ui.actionFont = font(15, 600)
	ui.labels["title"] = control("STATIC", productName, idWordmark, 13, 0, ui.brandFont)
	label("subtitle", "Local Windows desktop utility  |  v"+version+"  |  Read-only until you explicitly approve a change", ui.smallFont, true)
	makeModeControls()
	label("root", "Codex folder", ui.baseFont, false)
	label("out", "Save copies in", ui.baseFont, false)
	home, _ := os.UserHomeDir()
	root := os.Getenv("CODEX_HOME")
	if root == "" || !filepath.IsAbs(root) {
		root = filepath.Join(home, ".codex")
	}
	// No filesystem I/O in WM_CREATE. The user can select a different
	// existing output folder before requesting any writes.
	output := filepath.Join(home, "Documents")
	if ui.prefs.Root != "" {
		root = ui.prefs.Root
	}
	if ui.prefs.Out != "" {
		output = ui.prefs.Out
	}
	setText(ui.controls[idProjectRoot], ui.prefs.Project)
	checkToggle(idChatArchived, ui.prefs.Archive)
	checkToggle(idProjectGit, ui.prefs.Git)
	edit(idRoot, root)
	edit(idOut, output)
	button(idBrowseRoot, "Browse...")
	button(idBrowseOut, "Browse...")
	button(idScan, "SCAN READ-ONLY")
	button(idFind, "Find Codex folders")
	edit(idSearch, "")
	label("filter", "Filter results", ui.smallFont, true)
	control("BUTTON", "Unresolved only", idPending, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	label("stats", "READY  |  No files scanned", ui.sectionFont, false)
	label("scope", "Only config, history, session index and rollout state. Media, uploads and output files are never opened by the normal scanner.", ui.smallFont, true)
	list := control("SysListView32", "", idList, wsTabstop|wsBorder|1|4|8, 0, ui.baseFont)
	sendMessage.Call(list, lvmSetExtended, 0, 0x20|0x10000|0x4) // checkboxes: explicit manual pass
	themeList(list)
	themeChecks(list)
	for i, c := range []string{"Finding / review", "State file", "Action required", "Format", "Bytes", "Valid", "Invalid"} {
		col := lvcol{Mask: 1 | 2 | 4 | 8, Fmt: 0, Cx: 100, Text: u16(c), SubItem: int32(i)}
		sendMessage.Call(list, lvmInsertColumn, uintptr(i), uintptr(unsafe.Pointer(&col)))
	}
	label("detailLabel", "SELECTED FILE  /  RECOVERY DETAILS", ui.sectionFont, false)
	ui.labels["detail"] = control("EDIT", "Select a result after scanning. Use Read file to inspect a local read-only snapshot. Contents may be sensitive.", 0, esMultiline|esReadOnly|esAutoVscroll|wsVscroll|wsTabstop, 0x200, ui.baseFont)
	button(idView, "Read file")
	button(idReveal, "Reveal in Explorer")
	button(idVSCode, "VS Code")
	button(idVisualStudio, "Visual Studio")
	button(idCopyPath, "Copy path")
	button(idPrevPage, "Previous page")
	button(idNextPage, "Next page")
	button(idPass, "Pass / false positive")
	button(idDefer, "Defer")
	button(idConfirmIssue, "Confirm issue")
	button(idUndo, "Undo review")
	button(idVerify, "Verify / retry")
	button(idBackup, "Backup selected")
	button(idBackupAll, "Backup all valid")
	button(idPreserve, "Quarantine copy")
	button(idRecover, "Recover records")
	button(idRestore, "RESTORE backup")
	button(idReport, "Save scan report")
	button(idOpen, "Open output")
	label("live", "LIVE FILE CHANGES  /  optional, one file at a time", ui.sectionFont, false)
	control("BUTTON", "Codex is fully closed", idClosed, bsAutoCheckbox|wsTabstop, 0, ui.baseFont)
	label("confirm", "Type action below:", ui.smallFont, true)
	edit(idConfirm, "")
	button(idInstall, "REPLACE recovery")
	button(idIsolate, "ISOLATE live")
	button(idGuideToggle, "Advanced controls")
	button(idGuideNext, "1. Scan files")
	button(idGuideMore, "Search more locations")
	button(idGuideNextIssue, "Next unresolved file")
	button(idGuidePrepared, "Open recovery files")
	button(idGuideUndo, "Undo last install")
	label("guideStep", "STEP 1 / 5  |  Find and scan", ui.sectionFont, false)
	label("guideHint", "Select a Codex folder. Scan is read-only.", ui.baseFont, true)
	makeFooter()
	ui.ready = true
	layout()
	detail()
	refresh()
	trace("controls ready")
}
func move(h uintptr, x, y, w, hgt int) {
	if w < 0 {
		w = 0
	}
	if hgt < 0 {
		hgt = 0
	}
	moveWindow.Call(h, px(x), px(y), px(w), px(hgt), 1)
}
func layout() {
	if !ui.ready || ui.layingOut {
		return
	}
	ui.layingOut = true
	defer func() { ui.layingOut = false }()
	var r rect
	getClientRect.Call(ui.hwnd, uintptr(unsafe.Pointer(&r)))
	w := int(r.Right) * 96 / ui.dpi
	h := int(r.Bottom) * 96 / ui.dpi
	l := func(k string, x, y, ww, hh int) { move(ui.labels[k], x, y, ww, hh) }
	c := func(id, x, y, ww, hh int) { move(ui.controls[id], x, y, ww, hh) }
	m := 22
	right := w - m
	if ui.mode != modeSessions {
		layoutSalvageMode(w, h)
		return
	}
	if ui.guided {
		layoutGuided(w, h)
		return
	}
	showAdvancedControls()
	layoutModeHeader(w)
	l("root", m, 87, 182, 22)
	c(idRoot, 210, 83, w-210-294, 28)
	c(idBrowseRoot, right-263, 83, 91, 28)
	c(idScan, right-162, 83, 162, 28)
	c(idFind, right-162, 120, 162, 28)
	l("out", m, 124, 185, 22)
	c(idOut, 210, 120, w-210-294, 28)
	c(idBrowseOut, right-263, 120, 91, 28)
	l("stats", m, 163, w-44, 26)
	l("scope", m, 191, w-44, 22)
	l("filter", m, 218, 90, 24)
	c(idSearch, m+95, 214, w-300, 28)
	c(idPending, right-145, 214, 145, 28)
	// The list expands with the window. The details and action area stays accessible at minimum size.
	bottom := h - 324
	listH := bottom - 250
	if listH < 105 {
		listH = 105
	}
	c(idList, m, 250, w-44, listH)
	widths := []int{185, w - 44 - 185 - 156 - 108 - 90 - 55 - 55 - 22, 156, 108, 90, 55, 55}
	for i, v := range widths {
		if v < 80 && i == 1 {
			v = 80
		}
		sendMessage.Call(ui.controls[idList], lvmSetColumnWidth, uintptr(i), px(v))
	}
	y := 250 + listH + 8
	l("detailLabel", m, y, w-44, 23)
	if ui.viewer != nil {
		showWindow.Call(ui.controls[idList], 0)
		l("detailLabel", m, 250, w-44, 23)
		setText(ui.labels["detailLabel"], "READ-ONLY FILE VIEWER")
		l("detail", m, 276, w-44, y+106-276)
		setText(ui.controls[idView], "Back to list")
	} else {
		showWindow.Call(ui.controls[idList], 5)
		setText(ui.labels["detailLabel"], "SELECTED FILE  /  RECOVERY DETAILS")
		l("detail", m, y+26, w-44, 80)
		setText(ui.controls[idView], "Read file")
	}
	y += 110
	c(idView, m, y, 90, 30)
	c(idReveal, m+98, y, 143, 30)
	c(idVSCode, m+249, y, 90, 30)
	c(idVisualStudio, m+347, y, 115, 30)
	c(idCopyPath, m+470, y, 95, 30)
	c(idPrevPage, m+573, y, 106, 30)
	c(idNextPage, m+687, y, 100, 30)
	y += 37
	c(idPass, m, y, 155, 30)
	c(idDefer, m+163, y, 77, 30)
	c(idConfirmIssue, m+248, y, 120, 30)
	c(idUndo, m+376, y, 115, 30)
	c(idVerify, m+499, y, 135, 30)
	y += 38
	c(idBackup, m, y, 125, 30)
	c(idBackupAll, m+132, y, 130, 30)
	c(idPreserve, m+269, y, 125, 30)
	c(idRecover, m+401, y, 125, 30)
	c(idReport, m+533, y, 115, 30)
	c(idOpen, m+655, y, 105, 30)
	y += 40
	l("live", m, y, w-44, 24)
	y += 27
	c(idClosed, m, y, 165, 30)
	l("confirm", m+168, y+6, 116, 20)
	c(idConfirm, m+286, y, 89, 29)
	c(idInstall, m+382, y, 143, 30)
	c(idIsolate, m+532, y, 126, 30)
	c(idRestore, m+665, y, 137, 30)
	layoutFooter(w, h-23, 21)
}
func setEnabled(id int, v bool) {
	a := uintptr(0)
	if v {
		a = 1
	}
	enableWindow.Call(ui.controls[id], a)
}
func selected() (*Finding, int) {
	n, _, _ := sendMessage.Call(ui.controls[idList], lvmGetNext, ^uintptr(0), 2)
	i := int(int32(n))
	if !ui.hasScan || i < 0 || i >= len(ui.indices) {
		return nil, -1
	}
	return &ui.scan.Findings[ui.indices[i]], ui.indices[i]
}
func rootMatches() bool {
	if !ui.hasScan {
		return false
	}
	p, e := canonical(textOf(ui.controls[idRoot]))
	return e == nil && strings.EqualFold(p, ui.scan.Root)
}
func refresh() {
	if !ui.ready || ui.refreshing {
		return
	}
	ui.refreshing = true
	setEnabled(idCredit, !ui.busy)
	defer func() { ui.refreshing = false }()
	ok := !ui.busy && rootMatches()
	for _, id := range []int{idRoot, idOut, idBrowseRoot, idBrowseOut, idScan, idFind, idSearch, idPending, idClosed, idConfirm} {
		setEnabled(id, !ui.busy)
	}
	if ui.cancelDiscovery != nil {
		setEnabled(idFind, true)
		setText(ui.controls[idFind], "Cancel discovery")
	} else {
		setText(ui.controls[idFind], "Find Codex folders")
	}
	if ui.cancelScan != nil {
		setEnabled(idScan, true)
		setText(ui.controls[idScan], "CANCEL SCAN")
	} else {
		setText(ui.controls[idScan], "SCAN READ-ONLY")
	}
	setEnabled(idReport, ok)
	setEnabled(idOpen, !ui.busy && ui.lastFolder != "")
	f, _ := selected()
	selectedOK := ok && f != nil && ui.viewer == nil
	issue := selectedOK && f.VerifiedIssue && !reviewBlocks(*f)
	canReplace, canIsolate, canRestore := false, false, false
	if issue {
		_, g := ui.generated[f.Relative]
		canReplace = f.CanInstall && g
		canIsolate = f.CanIsolate
		canRestore = eligibleRestore(*f)
	}
	setEnabled(idBackup, selectedOK && streamTrusted(*f))
	setEnabled(idBackupAll, ok && ui.backups > 0 && ui.viewer == nil)
	setEnabled(idPreserve, issue && f.CanBackup)
	setEnabled(idRecover, issue && f.Status == partial && f.NonObjects == 0 && streamUTF8(f.Encoding))
	for _, id := range []int{idReveal, idCopyPath, idView, idVSCode, idVisualStudio} {
		setEnabled(id, ok && f != nil)
	}
	for _, id := range []int{idPass, idUndo} {
		setEnabled(id, selectedOK && f.SHA256 != "")
	}
	setEnabled(idDefer, selectedOK)
	setEnabled(idConfirmIssue, selectedOK && f.VerifiedIssue)
	setEnabled(idVerify, selectedOK)

	if ui.viewer != nil {
		setText(ui.controls[idPrevPage], "Previous page")
		setText(ui.controls[idNextPage], "Next page")
		setEnabled(idPrevPage, !ui.busy && ui.page > 0)
		setEnabled(idNextPage, !ui.busy && ui.page+1 < ui.viewer.pages())
	} else {
		setText(ui.controls[idPrevPage], "Prev results")
		setText(ui.controls[idNextPage], "Next results")
		setEnabled(idPrevPage, ok && ui.resultPage > 0)
		setEnabled(idNextPage, ok && ui.resultPage+1 < ui.resultPages)
	}
	checked, _, _ := sendMessage.Call(ui.controls[idClosed], 0xf0, 0, 0)
	typed := textOf(ui.controls[idConfirm])
	setEnabled(idInstall, canReplace && checked == 1 && typed == "REPLACE")
	setEnabled(idIsolate, canIsolate && checked == 1 && typed == "ISOLATE")
	setEnabled(idRestore, canRestore && checked == 1 && typed == "RESTORE")
	guideRefresh()
	refreshModes()
}
func notify(caption, s string, flags uintptr) uintptr {
	v, _, _ := messageBox.Call(ui.hwnd, ptr(u16(s)), ptr(u16(caption)), flags)
	return v
}
func status(s string) { setText(ui.labels["status"], s) }
func detail() {
	if ui.mode != modeSessions {
		salvageDetails()
		refresh()
		return
	}
	f, _ := selected()
	if f == nil {
		setText(ui.labels["detail"], "Select a result to see why it was classified. No record contents are displayed.")
		refresh()
		return
	}
	g, has := ui.generated[f.Relative]
	s := fmt.Sprintf("%s  |  %s  |  %s\r\n%s\r\nEncoding: %s   Raw zero bytes: %d   Intact: %d   Rejected: %d   Blank: %d\r\n%s\r\n%s", filepath.Join(ui.scan.Root, f.Relative), f.Kind, f.Status, f.Detail, f.Encoding, f.ZeroBytes, f.Valid, f.Invalid, f.Blank, f.Pattern, f.Diagnostics.summary())
	s += fmt.Sprintf("\r\nAction: %s\r\nReview decision: %s | Verification: %s | Decoded bytes: %d | Rejected bytes: %d", actionText(*f), f.Decision, f.Verification, f.DecodedBytes, f.RejectedBytes)
	if f.BackupComparison != "" {
		s += "\r\n" + f.BackupComparison
	}
	if f.Compressed {
		s += "\r\nZstandard: zero/character statistics and offsets refer to decompressed content, not container bytes."
	}
	if f.UnusualSeparators > 0 {
		s += fmt.Sprintf("\r\nUnicode separator inspector (%d total, %d outside strings; offsets %s):", f.UnusualSeparators, f.OutsideSeparators, func() string {
			if f.Compressed {
				return "decompressed"
			}
			return "original bytes"
		}())
		for _, c := range f.Characters {
			s += fmt.Sprintf("\r\nLine %d, byte %d (0x%X): %s - %s", c.Line, c.Offset, c.Offset, c.Code, c.Context)
		}
	}
	if has {
		s += fmt.Sprintf("\r\nRecovered output (%d intact records, %d bytes): %s", g.Valid, g.OutputBytes, g.Output)
	}
	if len(f.Rejected) > 0 {
		n := len(f.Rejected)
		if n > 25 {
			n = 25
		}
		s += fmt.Sprintf("\r\nRejected line numbers (first %d): %v", n, f.Rejected[:n])
	}
	if ui.guided {
		s = guideDetails(*f) + "\r\n\r\nTechnical details\r\n" + s
	}
	setText(ui.labels["detail"], s)
	refresh()
}
func populate(s ScanResult) {
	ui.scan = s
	ui.hasScan = true
	ui.generated = map[string]Generated{}
	ui.guideResults = map[string]CopySearch{}
	ui.plans = map[string]GuidedPlan{}
	if ui.guided && ui.mode == modeSessions {
		sendMessage.Call(ui.controls[idPending], 0xf1, 1, 0)
	}
	ui.resultPage = 0
	renderList()
}
func renderList() {
	s := ui.scan
	ui.counts = map[string]int{}
	ui.issues, ui.backups = 0, 0
	verifiedIssues := 0
	for _, f := range s.Findings {
		ui.counts[f.Status]++
		if streamTrusted(f) {
			ui.backups++
		}
		if pendingAction(f) {
			ui.issues++
		}
		if f.VerifiedIssue {
			verifiedIssues++
		}
	}
	ui.viewer = nil
	ui.rendering = true
	defer func() { ui.rendering = false }()
	pending, _, _ := sendMessage.Call(ui.controls[idPending], 0xf0, 0, 0)
	matching := pendingMatches(s, textOf(ui.controls[idSearch]), pending == 1)
	ui.matchingCount = len(matching)
	ui.indices, ui.resultPage, ui.resultPages = resultsPage(matching, ui.resultPage)
	list := ui.controls[idList]
	sendMessage.Call(list, wmSetRedraw, 0, 0)
	sendMessage.Call(list, lvmDeleteAll, 0, 0)
	for i, idx := range ui.indices {
		f := s.Findings[idx]
		label := f.Status
		if f.Decision != "" {
			label += " / " + f.Decision
		}
		v := []string{label, f.Relative, shortAction(f), f.Encoding, fmt.Sprintf("%d", f.Size), fmt.Sprintf("%d", f.Valid), fmt.Sprintf("%d", f.Invalid)}
		item := lvitem{Mask: 1, Item: int32(i), Text: u16(v[0])}
		sendMessage.Call(list, lvmInsertItem, 0, uintptr(unsafe.Pointer(&item)))
		state := uint32(0x1000)
		if f.Decision == "PASSED" {
			state = 0x2000
		}
		check := lvitem{State: state, StateMask: 0xf000}
		sendMessage.Call(list, lvmSetItemState, uintptr(i), uintptr(unsafe.Pointer(&check)))
		for col := 1; col < len(v); col++ {
			item = lvitem{SubItem: int32(col), Text: u16(v[col])}
			sendMessage.Call(list, lvmSetItemText, uintptr(i), uintptr(unsafe.Pointer(&item)))
		}
	}
	sendMessage.Call(list, wmSetRedraw, 1, 0)
	invalidateRect.Call(list, 0, 1)
	setText(ui.labels["stats"], fmt.Sprintf("%d/%d files | Page %d/%d | %d OK | %d unresolved | %d verified issues | %d review / unknown", ui.matchingCount, len(s.Findings), min(ui.resultPage+1, ui.resultPages), ui.resultPages, ui.counts[healthy], ui.issues, verifiedIssues, ui.counts[review]+ui.counts[notValidated]+ui.counts[inaccessible]+ui.counts[changed]))
	if len(ui.indices) > 0 {
		item := lvitem{State: 3, StateMask: 3}
		sendMessage.Call(list, lvmSetItemState, 0, uintptr(unsafe.Pointer(&item)))
	}
	layout()
	detail()
}
func clearScan() {
	ui.rendering = true
	defer func() { ui.rendering = false }()
	ui.hasScan = false
	ui.resultPage, ui.resultPages, ui.matchingCount = 0, 0, 0
	ui.issues, ui.backups = 0, 0
	ui.counts = nil
	ui.viewer = nil
	ui.indices = nil
	ui.scan = ScanResult{}
	ui.generated = map[string]Generated{}
	ui.guideResults = map[string]CopySearch{}
	ui.plans = map[string]GuidedPlan{}
	sendMessage.Call(ui.controls[idList], lvmDeleteAll, 0, 0)
	setText(ui.labels["stats"], "READY  |  Scan this folder to see findings")
	setText(ui.labels["detail"], "No current scan. Select Scan read-only.")
	layout()
	refresh()
}
func emit(e event) { events <- e; postMessage.Call(ui.hwnd, wmAppEvent, 0, 0) }
func progress() func(string, int, int) {
	last := time.Time{}
	return func(file string, i, n int) {
		if time.Since(last) > 120*time.Millisecond {
			last = time.Now()
			emit(event{kind: "progress", label: fmt.Sprintf("%d / %d  |  %s", i, n, file)})
		}
	}
}
func begin(s string) {
	stopDiscovery()
	ui.busy = true
	status(s)
	refresh()
}
func handleEvents() {
	for {
		select {
		case e := <-events:
			if len(e.updates) > 0 {
				renderScanEvents(e.updates)
				return
			}
			if e.gpt != nil {
				finishGPT(e)
				continue
			}
			if e.exported != nil {
				finishExport(e)
				continue
			}
			if e.workflow != nil {
				finishWorkflow(e.workflow)
				continue
			}
			if e.kind == "chat-search" || e.kind == "chat-export" {
				finishChatAction(e)
				continue
			}
			if e.kind == "project-copy-plan" || e.kind == "project-copy" {
				finishProjectCopy(e)
				continue
			}
			if e.kind == "salvage" {
				finishSalvage(e)
				continue
			}
			if e.kind == "guide-search" || e.kind == "guide-plan" || e.kind == "guide-install" || e.kind == "guide-undo" {
				finishGuide(e)
				continue
			}
			if e.kind == "progress" {
				if ui.easy.live != nil {
					setText(ui.labels["easyHelp"], e.label)
				}
				if ui.cancelScan != nil {
					setText(ui.labels["stats"], "SCANNING (read-only) | "+e.label)
				}
				status(e.label)
				continue
			}
			if e.kind == "discovery-progress" || e.kind == "discover" {
				if e.discoveryID != ui.discoveryID || ui.cancelDiscovery == nil {
					continue
				}
				if e.kind == "discovery-progress" {
					if !ui.busy {
						status(e.label)
					}
					continue
				}
				finishDiscovery(e)
				continue
			}
			ui.busy = false
			if e.kind == "scan" && ui.cancelScan != nil {
				ui.cancelScan()
				ui.cancelScan = nil
				if e.err == context.Canceled || e.err == context.DeadlineExceeded {
					clearScan()
					status("Scan canceled. No files changed; run a new scan when ready.")
					continue
				}
			}
			switch e.kind {
			case "review":
				if e.err == nil {
					for i := range ui.scan.Findings {
						if ui.scan.Findings[i].Relative == e.source.Relative {
							ui.scan.Findings[i] = e.source
							break
						}
					}
					delete(ui.generated, e.source.Relative)
					selectedRel := e.source.Relative
					updated := ui.scan
					gen := ui.generated
					populate(updated)
					ui.generated = gen
					for j, idx := range ui.indices {
						if ui.scan.Findings[idx].Relative == selectedRel {
							item := lvitem{State: 3, StateMask: 3}
							sendMessage.Call(ui.controls[idList], lvmSetItemState, uintptr(j), uintptr(unsafe.Pointer(&item)))
							break
						}
					}
					status("Verification/review updated. Live files unchanged.")
				}
			case "view":
				if e.err == nil {
					ui.viewer = e.view
					ui.page = 0
					showPage()
				}
			case "editor":
				if e.err == nil {
					finishEditor(e)
				}
			case "scan":
				if e.err == nil {
					populate(e.scan)
					status(fmt.Sprintf("Scan complete. %d state files; %d access/path warnings. No files changed.", len(e.scan.Findings), len(e.scan.Warnings)))
					if len(e.scan.Warnings) > 0 {
						warnings := e.scan.Warnings
						if len(warnings) > 10 {
							warnings = append(append([]string{}, warnings[:10]...), "More warnings in Save scan report.")
						}
						notify("Scan warnings", strings.Join(warnings, "\r\n"), 0x30)
					}
				}
			case "preserve":
				if e.preserved.Folder != "" {
					ui.lastFolder = e.preserved.Folder
				}
				if e.err == nil {
					for _, g := range e.preserved.Generated {
						ui.generated[g.Relative] = g
					}
					status(fmt.Sprintf("Preserved %d state file(s); %d issue(s). Originals unchanged.", len(e.preserved.Entries)-e.preserved.Errors, e.preserved.Errors))
					summary := fmt.Sprintf("Output: %s\nRecovered session files: %d\nFile errors: %d\n\nOriginals were not modified. See manifest.json for details.", e.preserved.Folder, len(e.preserved.Generated), e.preserved.Errors)
					for i, ent := range e.preserved.Entries {
						if i >= 6 {
							summary += "\nMore results in manifest.json"
							break
						}
						summary += "\n\n" + ent.Relative + "\n" + ent.Note + " " + ent.Error
					}
					notify("External copy results", summary, 0x40)
				}
			case "report":
				if e.err == nil {
					ui.lastFolder = filepath.Dir(e.path)
					status("Scan report saved. No live files changed.")
					notify("Report saved", e.path, 0x40)
				}
			case "live":
				if e.err == nil {
					notify("Live operation complete", e.label+"\n\nRescan before any further operation.", 0x40)
					clearScan()
					status("Live operation complete. Rescan required.")
				} else {
					clearScan()
					status("Live operation stopped. Inspect backups, then rescan.")
				}
				setText(ui.controls[idConfirm], "")
				sendMessage.Call(ui.controls[idClosed], 0xf1, 0, 0)
			}
			if e.err != nil {
				status("Operation stopped: " + e.err.Error())
				notify("Operation stopped", e.err.Error()+func() string {
					if e.path != "" {
						return "\nOutput / backup location: " + e.path
					}
					return ""
				}(), 0x30)
			}
			if e.kind != "view" {
				detail()
			}
			refresh()
		default:
			return
		}
	}
}
func browse(title string) string {
	var name [260]uint16
	bi := browseInfo{Owner: ui.hwnd, Display: &name[0], Title: u16(title), Flags: 0x1 | 0x40}
	p, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&bi)))
	if p == 0 {
		return ""
	}
	defer ole.NewProc("CoTaskMemFree").Call(p)
	var path [32768]uint16
	r, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(p, uintptr(unsafe.Pointer(&path[0])))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(path[:])
}
func command(id, code int) {
	if !ui.ready {
		return
	}
	if explanationCommand(id, code) || questionCommand(id, code) || (code == 0 && runFileAction(id)) || extraCommand(id, code) || easyCommand(id, code) || modeCommand(id, code) {
		return
	}
	if code == 0x300 {
		if id == idRoot && !ui.busy {
			stopDiscovery()
			ui.easy.picks = nil
			ui.easy.backPicks = nil
			ui.easy.viewCopies = false
			if ui.easy.autoSource {
				ui.easy.setEarlier("")
			}
			ui.easy.viewBackup = false
			ui.easy.solo = nil
			ui.easy.updateReport = ""
			ui.easy.matches = earlierResults{}
			ui.easy.last = ScanResult{}
			ui.easy.scan = ScanResult{}
			ui.easy.rescanned = rescanReceipt{}
			ui.easy.page = 0
			ui.easy.onlyProblems = false
			ui.easy.backup = ""
			clearChats()
			ui.deepRoot, ui.deepRelative = "", ""
			clearScan()
			if simpleMode() {
				renderEasy()
				status("Choose Scan files to scan this folder.")
				return
			}
			if ui.mode == modeChats {
				detail()
				status("Folder changed. Search this folder to see local chats.")
				return
			}
			status("Folder changed. Run a new scan.")
		}
		if id == idSearch && ui.hasScan && !ui.busy {
			ui.resultPage = 0
			renderList()
		}
		if id == idOut && ui.hasScan && !ui.busy {
			ui.guideResults = map[string]CopySearch{}
			ui.plans = map[string]GuidedPlan{}
			for i := range ui.scan.Findings {
				ui.scan.Findings[i].Decision = ""
				ui.scan.Findings[i].PriorBackupSHA256 = ""
				ui.scan.Findings[i].PriorBackupSize = 0
				ui.scan.Findings[i].PriorBackupRecords = 0
				ui.scan.Findings[i].BackupComparison = "Output changed; verify again to inspect the backup in this store."
			}
			status("Output store changed. Rescan to load reviews from this store.")
			renderList()
		}
		if id == idConfirm {
			refresh()
		}
		if id == idOut {
			if !ui.busy {
				var clear approvalBook
				clear.apply(ui.easy.scan)
				if ui.easy.solo != nil {
					clear.apply(ui.easy.solo.Scan)
				}
			}
			if !ui.busy && !ui.easy.hasBatch() && !ui.easy.separateBackup() {
				ui.easy.matches = earlierResults{}
				ui.easy.backPicks = nil
				ui.easy.viewBackup = false
			}
			ui.easy.updateReport = ""
			if ui.easy.autoSource {
				ui.easy.setEarlier("")
			}
			ui.easy.backup = ""
			delete(ui.salvageResults, modeChats)
			if simpleMode() {
				renderEasy()
			}
			if ui.mode == modeChats {
				detail()
			}
			refresh()
		}
		return
	}
	if code == 0 && id == idFind && ui.cancelDiscovery != nil {
		stopDiscovery()
		status("Discovery canceled. Browse, scan or search again.")
		refresh()
		return
	}
	if code == 0 && id == idScan && ui.cancelScan != nil {
		ui.cancelScan()
		status("Cancel requested. Finishing current read; no files will be changed.")
		return
	}
	if code == 0 && id == idGuideNext && ui.cancelGuide != nil {
		ui.cancelGuide()
		status("Cancel requested. No live files will change.")
		return
	}
	if code != 0 || ui.busy {
		return
	}
	switch id {
	case idGuideToggle:
		ui.guided = !ui.guided
		if ui.guided && ui.hasScan {
			sendMessage.Call(ui.controls[idPending], 0xf1, 1, 0)
			renderList()
		}
		if ui.viewer != nil {
			showPage()
		} else {
			detail()
		}
		layout()
		refresh()
	case idGuideNext, idGuideMore, idGuideNextIssue, idGuidePrepared, idGuideUndo:
		guideCommand(id)
	case idPending:
		if ui.hasScan {
			ui.resultPage = 0
			renderList()
		}
	case idFind:
		deep := notify("Find Codex folders", "Search all accessible local drives? Yes = deep search (can take time). No = common locations and CODEX_HOME only.", 0x3|0x20|0x200)
		if deep == 2 {
			return
		}
		startDiscovery(deep == 6, false)
	case idView:
		if ui.viewer != nil {
			ui.viewer = nil
			detail()
			layout()
		} else {
			beginView()
		}
	case idReveal, idCopyPath:
		p, _, e := selectedPath()
		if e != nil && p != "" && rootMatches() {
			if id == idCopyPath {
				e = copyPath(p)
				if e == nil {
					status("Copied unavailable file path: " + p)
					return
				}
			} else if _, er := safeExisting(filepath.Dir(p), true); er == nil {
				e = openFolder(filepath.Dir(p))
				if e == nil {
					status("File unavailable; opened containing folder.")
					return
				}
			}
		}
		if e == nil {
			if id == idReveal {
				e = revealFile(p)
			} else {
				e = copyPath(p)
			}
		}
		if e != nil {
			notify("File navigation", e.Error(), 0x30)
		} else {
			status(p)
		}
	case idVSCode, idVisualStudio:
		beginEditor(id)
	case idPrevPage:
		if ui.viewer != nil && ui.page > 0 {
			ui.page--
			showPage()
		} else if ui.viewer == nil && ui.resultPage > 0 {
			ui.resultPage--
			renderList()
		}
	case idNextPage:
		if ui.viewer != nil && ui.page+1 < ui.viewer.pages() {
			ui.page++
			showPage()
		} else if ui.viewer == nil && ui.resultPage+1 < ui.resultPages {
			ui.resultPage++
			renderList()
		}
	case idBrowseRoot:
		stopDiscovery()
		refresh()
		if p := browse("Select the Codex data folder (.codex)"); p != "" {
			setText(ui.controls[idRoot], p)
		}
	case idBrowseOut:
		if p := browse("Select an existing backup folder outside .codex"); p != "" {
			setText(ui.controls[idOut], p)
		}
	case idScan:
		r := textOf(ui.controls[idRoot])
		clearScan()
		ctx, cancel := context.WithCancel(context.Background())
		ui.cancelScan = cancel
		begin("Enumerating allowlisted state paths (read-only)...")
		setText(ui.labels["stats"], "SCANNING | Enumerating allowlisted state paths...")
		out := textOf(ui.controls[idOut])
		go func() {
			s, e := scanContext(ctx, r, progress())
			if e == nil {
				if er := attachDecisionsContext(ctx, &s, out); er != nil {
					if ctx.Err() != nil {
						emit(event{kind: "scan", err: ctx.Err()})
						return
					}
					s.Warnings = append(s.Warnings, "Review metadata not loaded: "+er.Error())
				}
			}
			emit(event{kind: "scan", scan: s, err: e})
		}()
	case idPass, idDefer, idConfirmIssue, idUndo, idVerify:
		f, _ := selected()
		if f == nil || !rootMatches() {
			return
		}
		decision := map[int]string{idPass: "PASSED", idDefer: "DEFERRED", idConfirmIssue: "CONFIRMED", idUndo: "", idVerify: "VERIFY"}[id]
		reviewAction(*f, decision)
	case idBackup, idBackupAll, idPreserve, idRecover:
		if !rootMatches() {
			return
		}
		s := ui.scan
		out := textOf(ui.controls[idOut])
		mode := "backup"
		caption := "Create/update the selected validated rolling backup"
		if id == idBackupAll {
			var selected []Finding
			for _, f := range s.Findings {
				if streamTrusted(f) {
					selected = append(selected, f)
				}
			}
			s.Findings = selected
			caption = fmt.Sprintf("Create/update rolling backups for %d automatically validated files", len(selected))
		} else {
			f, _ := selected()
			if f == nil {
				return
			}
			s.Findings = []Finding{*f}
			if id == idPreserve {
				mode = "quarantine"
				caption = "Copy the verified damaged original to external quarantine (does NOT remove it)"
			}
			if id == idRecover {
				mode = "recover"
				caption = fmt.Sprintf("Preserve original externally and export %d intact records; %d rejected records (%d bytes) will NOT be reconstructed", f.Valid, f.Invalid, f.RejectedBytes)
			}
		}
		if notify("Confirm external copies", caption+"?\n\nWrites only to the chosen external output. No live Codex file will be changed. Existing good backups remain protected; copies may contain sensitive data.", 0x4|0x20|0x100) != 6 {
			return
		}
		begin("Creating verified external copy...")
		go func() {
			p, e := preserveMode(s, out, mode, progress())
			emit(event{kind: "preserve", preserved: p, err: e, path: p.Folder})
		}()
	case idReport:
		if !rootMatches() {
			return
		}
		s := ui.scan
		out := textOf(ui.controls[idOut])
		begin("Writing metadata-only scan report...")
		go func() { p, e := saveReport(s, out); emit(event{kind: "report", path: p, err: e}) }()
	case idOpen:
		if ui.lastFolder != "" {
			shell.NewProc("ShellExecuteW").Call(ui.hwnd, ptr(u16("open")), ptr(u16(ui.lastFolder)), 0, 0, 1)
		}
	case idClosed:
		refresh()
	case idInstall, idIsolate, idRestore:
		if !rootMatches() {
			return
		}
		fp, _ := selected()
		if fp == nil {
			return
		}
		f := *fp
		s := ui.scan
		out := textOf(ui.controls[idOut])
		action := "REPLACE"
		var g *Generated
		if id == idIsolate {
			action = "ISOLATE"
		} else if id == idRestore {
			action = "RESTORE"
		} else {
			gg, ok := ui.generated[f.Relative]
			if !ok {
				return
			}
			g = &gg
		}
		typed := textOf(ui.controls[idConfirm])
		checked, _, _ := sendMessage.Call(ui.controls[idClosed], 0xf0, 0, 0)
		if typed != action || checked != 1 {
			return
		}
		if action == "REPLACE" && !f.CanInstall || action == "ISOLATE" && !f.CanIsolate || action == "RESTORE" && !eligibleRestore(f) {
			return
		}
		if e := checkCodexClosed(); e != nil {
			notify("Close Codex first", e.Error(), 0x30)
			return
		}
		warning := fmt.Sprintf("%s THIS LIVE FILE?\n\n%s\n\nA verified external backup and same-directory original will be retained. Codex must remain closed.", action, filepath.Join(s.Root, f.Relative))
		if action == "REPLACE" {
			warning += fmt.Sprintf("\n\nOnly %d intact records will be installed. %d damaged records (%d bytes, excluding any normalization of line endings) are excluded. Valid JSON does not guarantee a fully usable Codex session.", f.Valid, f.Invalid, f.RejectedBytes)
			warning += fmt.Sprintf("\nOriginal size: %d bytes; recovered size: %d bytes; net difference: %d bytes (includes line-ending normalization).", f.Size, g.OutputBytes, f.Size-g.OutputBytes)
		} else if action == "RESTORE" {
			warning += fmt.Sprintf("\n\nRestore the previewed validated backup for this exact path.\nCurrent: %d bytes, %d intact records.\nBackup: %d bytes, %d records.\nBackup SHA-256: %s\nNewer records absent from that copy will not appear in the restored file. Your original remains preserved.", f.Size, f.Valid, f.PriorBackupSize, f.PriorBackupRecords, f.PriorBackupSHA256)
		} else {
			warning += "\n\nThe live filename will be moved out of Codex's recognized state paths; no replacement is installed. Codex may reset the associated state."
		}
		if notify("FINAL CONFIRMATION - changes live data", warning, 0x4|0x30|0x100) != 6 {
			return
		}
		begin("Verifying backup and performing approved live operation...")
		go func() {
			m, e := applyLive(s, f, g, out, action, typed, checked == 1)
			emit(event{kind: "live", label: m, path: m, err: e})
		}()
	}
}
func windowProc(h uintptr, m uint32, w, l uintptr) uintptr {
	switch m {
	case 0x113:
		if w == configTimer {
			checkConfigTimer()
			return 0
		}
	case 0x2c:
		mm, ok := nativeValue[menuMetrics](l)
		if ok && mm.kind == 1 && mm.data >= 801 && mm.data <= 802 && windowReply[menuMetrics](l, uint32(scale(43)), uint32(scale(26))) {
			return 1
		}
		return 0
	case 0x120:
		if w>>16 == 0 && w&0xffff == 'f' || w&0xffff == 'F' && w>>16 == 0 {
			return 2 << 16
		}
		if w>>16 == 0 && (w&0xffff == 'h' || w&0xffff == 'H') {
			return 2<<16 | 1
		}
	case 0x2b:
		draw, ok := nativeValue[drawControl](l)
		if !ok {
			return 0
		}
		if themeButton(&draw) {
			return 1
		}
	case wmCreate:
		ui.hwnd = h
		darkCaption()
		makeControls()
		return 0
	case wmSize:
		layout()
		return 0
	case wmGetMinMax:
		minH := 705
		if ui.mode == modeSessions || ui.mode == modeDeep {
			minH = 810
		}
		windowReply[minmax](l, uint32(scale(900)), uint32(scale(minH)))
		return 0
	case wmCommand:
		command(int(w&0xffff), int((w>>16)&0xffff))
		return 0
	case 0x117:
		if ui.ready {
			updateFileMenu()
		}
	case 0x7b:
		if ui.ready && contextMenuFor(w, l) {
			return 0
		}
	case wmNotify:
		if l != 0 && ui.ready {
			n, ok := listNotice(l)
			if !ok {
				return 0
			}
			if n.Code == -12 {
				d, valid := nativeValue[colorDraw](l)
				if !valid || d.hdr != n {
					return 0
				}
				ret := tintResult(&d)
				if d.stage == 0x30001 {
					windowReply[colorDraw](l, d.text, d.back)
				}
				return ret
			}
			if n.Code == -5 && !ui.busy {
				var pt point
				user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
				if showRowMenu(int(n.IDFrom), pt.X, pt.Y, false) {
					return 1
				}
			}
			if n.IDFrom == idEasyList && simpleMode() && n.Code == -101 {
				c, valid := nativeValue[listChange](l)
				if valid && c.Header == n {
					onEasySelection(&c)
				}
				return 0
			}
			if n.IDFrom == idChatList && ui.mode == modeChats && !ui.chats.rendering && !ui.busy {
				if n.Code == -101 {
					detail()
				}
				return 0
			}
			if n.IDFrom == idList && n.Code == -101 && !ui.rendering && !ui.layingOut && ui.viewer == nil {
				c, valid := nativeValue[listChange](l)
				if !valid || c.Header != n {
					return 0
				}
				if (c.NewState^c.OldState)&0xf000 != 0 && c.Item >= 0 && int(c.Item) < len(ui.indices) && !ui.busy && c.OldState&0xf000 != 0 {
					index := ui.indices[int(c.Item)]
					if index < 0 || index >= len(ui.scan.Findings) {
						return 0
					}
					f := ui.scan.Findings[index]
					want := c.NewState&0xf000 == 0x2000
					old := uint32(0x1000)
					if f.Decision == "PASSED" {
						old = 0x2000
					}
					ui.rendering = true
					item := lvitem{State: old, StateMask: 0xf000}
					sendMessage.Call(ui.controls[idList], lvmSetItemState, uintptr(c.Item), uintptr(unsafe.Pointer(&item)))
					ui.rendering = false
					if want {
						reviewAction(f, "PASSED")
					} else if f.Decision == "PASSED" {
						reviewAction(f, "")
					}
					return 0
				}
				if (c.NewState^c.OldState)&2 != 0 && !ui.selectionPending {
					ui.selectionPending = true
					postMessage.Call(h, wmAppSelection, 0, 0)
				}
			}
			if n.IDFrom == idList && n.Code == -3 && !ui.busy {
				beginView()
			}
		}
		return 0
	case wmAppSelection:
		ui.selectionPending = false
		if !ui.rendering && ui.viewer == nil {
			if ui.mode == modeDeep {
				ui.deepRoot, ui.deepRelative = "", ""
			}
			detail()
		}
		return 0
	case wmAppEvent:
		handleEvents()
		return 0
	case wmCtlColorStatic, wmCtlColorEdit:
		if ui.ready {
			if l == ui.labels["detail"] || l == ui.labels["pageBody"] || l == ui.labels["pageAskBody"] || l == ui.labels["pageWhyBody"] || l == ui.controls[idDeepSource] || m == wmCtlColorEdit {
				setTextColor.Call(w, ink)
				setBkColor.Call(w, surface)
				return ui.white
			}
			color := ink
			if ui.muted[l] {
				color = dim
			}
			if l == ui.labels["status"] || l == ui.labels["pageAskStatus"] {
				color = cyan
			}
			if l == ui.labels["easyTitle"] && ui.easy.live != nil {
				color = mint
			}
			setTextColor.Call(w, color)
			setBkMode.Call(w, 1)
			return ui.brush
		}
	case wmClose:
		if ui.cancelSalvage != nil {
			ui.cancelSalvage()
			status("Cancel requested. Close again when the operation has stopped.")
			return 0
		}
		if ui.cancelGuide != nil {
			ui.cancelGuide()
			status("Cancel requested. Close after search stops.")
			return 0
		}
		if ui.cancelScan != nil {
			ui.cancelScan()
			stopDiscovery()
			destroyWindow.Call(h)
			return 0
		}
		if ui.busy {
			notify("Operation running", "Wait for this operation to finish before closing the window.", 0x40)
			return 0
		}
		if waitingConfig(ui.easy.batch) {
			if notify("Stop checking for new settings?", "The disabled original and its backup are safe. You can reopen the safety folder while config.toml is absent.\n\n"+ui.easy.batch.Folder+"\n\nClose this window?", 0x134) != 6 {
				return 0
			}
		} else if ui.easy.batch.heldCount() > 0 && notify("Originals are still outside Codex", fmt.Sprintf("%d files remain in Safety. Keep Codex closed until you restore a repair or return its original. Reopen using File > Reopen safety folder and select\n\n%s\n\nClose this window?", ui.easy.batch.heldCount(), ui.easy.batch.Folder), 0x134) != 6 {
			return 0
		}
		stopDiscovery()
		destroyWindow.Call(h)
		return 0
	case wmDestroy:
		postQuit.Call(0)
		return 0
	}
	r, _, _ := defWindow.Call(h, uintptr(m), w, l)
	return r
}

var traceStartup bool

func trace(s string) {
	if traceStartup {
		fmt.Fprintln(os.Stderr, time.Now().Format("15:04:05.000"), s)
	}
}
func main() {
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "-verify-runtime" {
		if e := verifyRuntime(); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		if len(setupPayload) > 0 {
			files, e := installEntries(setupPayload, setupDigest)
			if e != nil || hash(files[applicationFile]) != setupApplicationHash {
				fmt.Fprintln(os.Stderr, "Invalid embedded application")
				os.Exit(1)
			}
		}
		fmt.Println(productName, version, "offline runtime OK")
		return
	}
	if len(setupPayload) > 0 {
		args = nil
	}
	safeStart := false
	chatDemo := false
	recoveryDemo := false
	if len(args) > 0 {
		guiArgs := true
		for _, a := range args {
			switch a {
			case "-gui-no-discovery":
				safeStart = true
			case "-gui-chat-demo":
				safeStart, chatDemo = true, true
			case "-gui-recovery-demo":
				safeStart, recoveryDemo = true, true
			case "-gui-trace":
				traceStartup = true
			default:
				guiArgs = false
			}
		}
		if !guiArgs {
			os.Exit(runCLI(args))
		}
	}
	trace("starting GUI " + version)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetProcessDPIAware").Call()
	ui.dpi = 96
	dc, _, _ := user32.NewProc("GetDC").Call(0)
	if dc != 0 {
		v, _, _ := gdi.NewProc("GetDeviceCaps").Call(dc, 88)
		if v >= 96 && v <= 384 {
			ui.dpi = int(v)
		}
		user32.NewProc("ReleaseDC").Call(0, dc)
	}
	trace("initializing COM and native controls")
	ole.NewProc("CoInitializeEx").Call(0, 2)
	defer ole.NewProc("CoUninitialize").Call()
	ci := commonInit{Size: 8, Classes: 1 | 0x20}
	comctl.NewProc("InitCommonControlsEx").Call(uintptr(unsafe.Pointer(&ci)))
	ui.inst, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	ui.brush, _, _ = createBrush.Call(night)
	ui.white, _, _ = createBrush.Call(surface)
	cursor, _, _ := loadCursor.Call(0, 32512)
	icon, _, _ := loadIcon.Call(ui.inst, 101)
	if icon == 0 {
		icon, _, _ = loadIcon.Call(0, 32512)
	}
	if len(setupPayload) > 0 {
		runSetupWindow(cursor, icon)
		return
	}
	class := u16("CodexRecoveryNativeWindow")
	wc := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Style: 3, Proc: syscall.NewCallback(windowProc), Instance: ui.inst, Icon: icon, Cursor: cursor, Background: ui.brush, Name: class, IconSm: icon}
	r, _, _ := registerClass.Call(uintptr(unsafe.Pointer(&wc)))
	if r == 0 {
		notify("Startup error", "Could not register Windows application window.", 0x10)
		return
	}
	sw, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	sh, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	width, height := scale(1120), scale(820)
	if int(sw) < width {
		width = int(sw) - 30
	}
	if int(sh) < height {
		height = int(sh) - 70
	}
	x, y := (int(sw)-width)/2, (int(sh)-height)/2
	ui.prefs = initialPreferences()
	var prefsErr error
	if !chatDemo && !recoveryDemo && !safeStart {
		if p := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(p) {
			ui.settingsPath = filepath.Join(p, "CodexRecovery", "properties-v310.json")
			ui.prefs, ui.settingsDigest, prefsErr = readPreferences(ui.settingsPath)
		}
	}
	if !safeStart {
		if exe, e := os.Executable(); e == nil {
			ui.support = loadSupportProfile(filepath.Dir(exe))
		}
	}
	trace("creating main window")
	caption := productName + "  " + version
	if chatDemo || recoveryDemo {
		caption += "  |  Demo"
	}
	h, _, _ := createWindow.Call(0, ptr(class), ptr(u16(caption)), wsOverlapped|wsClipChildren, uintptr(int32(x)), uintptr(int32(y)), uintptr(width), uintptr(height), 0, 0, ui.inst, 0)
	if h == 0 {
		notify("Startup error", "Could not create the application window.", 0x10)
		return
	}
	trace("showing main window")
	showWindow.Call(h, 5)
	updateWindow.Call(h)
	setFocus.Call(ui.controls[idEasyScan])
	trace("window visible; entering message loop")
	if chatDemo || recoveryDemo {
		exe, err := os.Executable()
		if err != nil {
			notify("Demo unavailable", err.Error(), 0x30)
			return
		}
		root, out, e := newDemo(filepath.Dir(exe), chatDemo)
		if e != nil {
			notify("Demo unavailable", e.Error(), 0x30)
			return
		}
		setText(ui.controls[idRoot], root)
		setText(ui.controls[idOut], out)
		if chatDemo {
			switchMode(modeChats)
			chatCommand(idChatFind, 0)
		} else {
			status("Sample files loaded. Choose Scan files to start.")
		}
	} else if prefsErr != nil {
		status(prefsErr.Error())
	} else if ui.prefs.Root != "" {
		status("Saved folders loaded. Select Check files to begin.")
		if hint := historyNotice(textOf(ui.controls[idRoot]), textOf(ui.controls[idOut])); hint != "" {
			status(hint)
		}
	} else if !safeStart {
		startDiscovery(false, true)
	} else {
		status("Safe start: discovery disabled. Browse or Find Codex folders manually.")
	}
	var m msg
	for {
		v, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(v) <= 0 {
			break
		}
		if pageKey(m) {
			continue
		}
		if ui.mode == modeChats && m.Message == 0x100 && m.WParam == 13 && m.Hwnd == ui.controls[idChatQuery] && !ui.busy {
			command(idChatFind, 0)
			continue
		}
		handled, _, _ := isDialogMessage.Call(h, uintptr(unsafe.Pointer(&m)))
		if handled == 0 {
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	for _, o := range []uintptr{ui.baseFont, ui.smallFont, ui.titleFont, ui.sectionFont, ui.brandFont, ui.actionFont, ui.brush, ui.white} {
		if o != 0 {
			deleteObject.Call(o)
		}
	}
}

func chooseDiscovered(roots []string) string {
	if len(roots) == 1 {
		return roots[0]
	}
	for _, p := range roots {
		r := notify("Choose discovered Codex folder", p+"\n\nYes = select this folder; No = next candidate; Cancel = stop. Click Scan read-only when ready.", 0x3|0x20|0x200)
		if r == 6 {
			return p
		}
		if r == 2 {
			return ""
		}
	}
	return ""
}
func showPage() {
	v := ui.viewer
	if v == nil {
		return
	}
	setText(ui.labels["detail"], fmt.Sprintf("%s | %s | page %d/%d\r\n%s\r\n\r\n%s", v.Path, v.Encoding, ui.page+1, v.pages(), v.Notice, v.page(ui.page)))
	status(fmt.Sprintf("Read-only viewer | page %d/%d | %s", ui.page+1, v.pages(), v.Path))
	layout()
	refresh()
}

// Discovery is independent of scan/write busy state. Cancel detaches the
// request immediately; a stale result cannot overwrite a manually chosen root.
func stopDiscovery() {
	if ui.cancelDiscovery != nil {
		ui.cancelDiscovery()
		ui.cancelDiscovery = nil
		ui.discoveryID++
	}
}
func finishDiscovery(e event) {
	stopDiscovery()
	defer refresh()
	if e.discovery.Cancelled {
		status("Discovery canceled or timed out. Browse or Find Codex folders.")
		return
	}
	roots := e.discovery.Roots
	if len(roots) == 0 {
		status("No common Codex folder found. Browse or use Find Codex folders for deep search.")
		return
	}
	chosen := ""
	if e.auto {
		// Prefer CODEX_HOME, then the current profile; no popup on startup.
		chosen = roots[0]
	} else {
		chosen = chooseDiscovered(roots)
	}
	if chosen == "" {
		status("Discovery complete; no folder selected.")
		return
	}
	setText(ui.controls[idRoot], chosen)
	status("Codex folder selected. Choose Scan files to begin.")
}
func startDiscovery(deep, auto bool) {
	stopDiscovery()
	var ctx context.Context
	var cancel context.CancelFunc
	if auto {
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	ui.cancelDiscovery = cancel
	ui.discoveryID++
	id := ui.discoveryID
	status("Finding Codex folders in background. Browse or scan at any time.")
	refresh()
	if auto {
		// The timeout also updates the GUI if an OS filesystem request never
		// returns. No worker writes to the filesystem during discovery.
		go func() {
			<-ctx.Done()
			if ctx.Err() == context.DeadlineExceeded {
				emit(event{kind: "discover", discoveryID: id, auto: true, discovery: Discovery{Cancelled: true}})
			}
		}()
	}
	go func() {
		last := time.Time{}
		progress := func(p string, i, n int) {
			if ctx.Err() != nil || time.Since(last) < 200*time.Millisecond {
				return
			}
			last = time.Now()
			emit(event{kind: "discovery-progress", discoveryID: id, label: fmt.Sprintf("Checked %d directories: %s", i, p)})
		}
		var d Discovery
		if auto {
			d = discoverQuick(ctx)
		} else {
			d = discoverContext(ctx, deep, nil, progress)
		}
		if ctx.Err() != nil {
			d.Cancelled = true
		}
		emit(event{kind: "discover", discoveryID: id, auto: auto, discovery: d})
	}()
}

func reviewAction(f Finding, decision string) {
	if ui.busy || !rootMatches() {
		return
	}
	s := ui.scan
	out := textOf(ui.controls[idOut])
	if decision == "DEFERRED" && f.SHA256 == "" {
		for i := range ui.scan.Findings {
			if ui.scan.Findings[i].Relative == f.Relative {
				ui.scan.Findings[i].Decision = "DEFERRED THIS SCAN"
				break
			}
		}
		renderList()
		status("Deferred for this scan only; no content hash available for durable review.")
		return
	}
	if decision != "VERIFY" && f.SHA256 == "" {
		notify("No fingerprint", "This file could not be validated or hashed. Retry or locate it; a durable approval cannot be attached safely.", 0x30)
		return
	}
	if decision != "VERIFY" {
		message := "Save manual review decision " + decision + " for this exact SHA-256? The automated status remains unchanged. A pass/defer blocks issue actions, and never makes an invalid file eligible for a good backup."
		if decision == "" {
			message = "Undo the saved manual review for this file? Automated checks and confirmations still apply."
		}
		if notify("Confirm review", message+"\n\n"+f.Relative, 0x4|0x20|0x100) != 6 {
			return
		}
	}
	begin("Verifying selected file (read-only)...")
	go func() {
		if decision == "VERIFY" {
			g := inspectState(context.Background(), s.Root, f.Relative, nil)
			snap := ScanResult{Root: s.Root, Findings: []Finding{g}}
			err := attachDecisions(&snap, out)
			if err == nil {
				g = snap.Findings[0]
			} else {
				g.Detail += ". Review metadata not loaded: " + err.Error()
			}
			emit(event{kind: "review", source: g})
			return
		}
		g, e := saveDecision(s, f, out, decision)
		emit(event{kind: "review", source: g, err: e})
	}()
}

func actionText(f Finding) string {
	if reviewBlocks(f) || f.Decision == "DEFERRED THIS SCAN" {
		return "Reviewed/deferred; issue actions blocked."
	}
	switch f.Status {
	case healthy:
		return "No repair. Optional validated rolling backup."
	case partial:
		return "Preserve exact original and export intact records; missing records require a backup."
	case backupNeeded:
		return "No safe reconstruction from damaged bytes; look for an earlier backup."
	case inaccessible:
		return "Retry or locate the file; not proof of corruption."
	case notValidated:
		return "Validation incomplete or format mismatch; do not repair."
	case changed:
		return "Close Codex or wait for write to finish, then verify again."
	default:
		return "Inspect or defer. No destructive action from this status."
	}
}
