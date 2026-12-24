//go:build windows

// Native Win32 desktop GUI — a real application window built directly on the
// user32/gdi32 API via syscall (no CGO, no toolkit, no WebView2 runtime).
// Custom dark theme, gradient-branded header, owner-drawn accent button.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	msimg32  = syscall.NewLazyDLL("msimg32.dll")

	pRegisterClassExW = user32.NewProc("RegisterClassExW")
	pCreateWindowExW  = user32.NewProc("CreateWindowExW")
	pDefWindowProcW   = user32.NewProc("DefWindowProcW")
	pGetMessageW      = user32.NewProc("GetMessageW")
	pTranslateMessage = user32.NewProc("TranslateMessage")
	pDispatchMessageW = user32.NewProc("DispatchMessageW")
	pPostQuitMessage  = user32.NewProc("PostQuitMessage")
	pShowWindow       = user32.NewProc("ShowWindow")
	pUpdateWindow     = user32.NewProc("UpdateWindow")
	pLoadCursorW      = user32.NewProc("LoadCursorW")
	pSendMessageW     = user32.NewProc("SendMessageW")
	pSetWindowTextW   = user32.NewProc("SetWindowTextW")
	pGetWindowTextW   = user32.NewProc("GetWindowTextW")
	pGetWinTextLenW   = user32.NewProc("GetWindowTextLengthW")
	pMoveWindow       = user32.NewProc("MoveWindow")
	pGetClientRect    = user32.NewProc("GetClientRect")
	pSetTimer         = user32.NewProc("SetTimer")
	pBeginPaint       = user32.NewProc("BeginPaint")
	pEndPaint         = user32.NewProc("EndPaint")
	pFillRect         = user32.NewProc("FillRect")
	pDrawTextW        = user32.NewProc("DrawTextW")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pAppendMenuW         = user32.NewProc("AppendMenuW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pLoadImageW          = user32.NewProc("LoadImageW")

	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")

	pShellExecuteW = shell32.NewProc("ShellExecuteW")

	pCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	pCreateFontW      = gdi32.NewProc("CreateFontW")
	pSetTextColor     = gdi32.NewProc("SetTextColor")
	pSetBkColor       = gdi32.NewProc("SetBkColor")
	pSetBkMode        = gdi32.NewProc("SetBkMode")
	pSelectObject     = gdi32.NewProc("SelectObject")

	pGradientFill = msimg32.NewProc("GradientFill")
)

const (
	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmPaint          = 0x000F
	wmCommand        = 0x0111
	wmTimer          = 0x0113
	wmSetFont        = 0x0030
	wmCtlColorEdit   = 0x0133
	wmCtlColorBtn    = 0x0135
	wmCtlColorStatic = 0x0138
	wmDrawItem       = 0x002B

	wsOverlapped = 0x00CF0000
	wsChild      = 0x40000000
	wsVisible    = 0x10000000
	wsBorder     = 0x00800000
	wsVScroll    = 0x00200000
	wsTabstop    = 0x00010000

	esMultiline    = 0x0004
	esReadonly     = 0x0800
	esAutoVScr     = 0x0040
	esAutoHScr     = 0x0080
	bsOwnerDraw    = 0x000B
	bsAutoCheckbox = 0x0003
	bmGetCheck     = 0x00F0
	bstChecked     = 1

	// combobox
	cbsDropdownList = 0x0003
	cbAddString     = 0x0143
	cbGetCurSel     = 0x0147
	cbSetCurSel     = 0x014E

	swHide     = 0
	swShow     = 5
	swRestore  = 9
	idcArrow   = 32512
	sizeMin    = 1      // SIZE_MINIMIZED
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	dtSingleLine = 0x0020
	dtVCenter    = 0x0004
	dtCenter     = 0x0001
	dtLeft       = 0x0000
	dtEllipsis   = 0x8000
	transparent  = 1
	cleartype    = 5
	fwBold       = 700
	fwSemi       = 600
	fwNormal     = 400
	fixedPitch   = 1

	headerH = 58
	btnID   = 1000

	// tray popup-menu command IDs
	menuOpen  = 2001
	menuStop  = 2002
	menuShow  = 2003
	menuQuit  = 2004
	mfString  = 0x0000
	mfSepar   = 0x0800
	tpmRight  = 0x0002 // TPM_RIGHTBUTTON
	tpmReturn = 0x0100 // TPM_RETURNCMD

	// LoadImage
	imageIcon      = 1
	lrDefaultSize  = 0x0040
	lrShared       = 0x8000
	wmSetIcon      = 0x0080
	iconSmall      = 0
	iconBig        = 1
	rtGroupIconOrd = 1 // first RT_GROUP_ICON ordinal in the embedded resource
)

type pointW struct{ x, y int32 }

func rgb(r, g, b uint32) uintptr { return uintptr(r | g<<8 | b<<16) }

// palette
var (
	cBg     = rgb(17, 19, 28)
	cInput  = rgb(30, 34, 48)
	cText   = rgb(228, 231, 240)
	cSub    = rgb(150, 205, 245)
	cBtn    = rgb(124, 92, 246)
	cBtnTxt = rgb(255, 255, 255)
	// header gradient endpoints (purple -> cyan)
	gR1, gG1, gB1 uint16 = 124 << 8, 92 << 8, 246 << 8
	gR2, gG2, gB2 uint16 = 56 << 8, 189 << 8, 248 << 8
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgW struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type rectW struct{ left, top, right, bottom int32 }

type paintStruct struct {
	hdc        uintptr
	fErase     int32
	rcPaint    rectW
	fRestore   int32
	fIncUpdate int32
	rgbRsvd    [32]byte
}

type triVertex struct {
	x, y                    int32
	red, green, blue, alpha uint16
}
type gradientRect struct{ upperLeft, lowerRight uint32 }

type drawItemStruct struct {
	CtlType    uint32
	CtlID      uint32
	itemID     uint32
	itemAction uint32
	itemState  uint32
	hwndItem   uintptr
	hDC        uintptr
	rcItem     rectW
	itemData   uintptr
}

// app state
var (
	hInst      uintptr
	fontTitle  uintptr
	fontSub    uintptr
	fontUI     uintptr
	fontMono   uintptr
	bgBrush    uintptr
	inputBrush uintptr
	btnBrush   uintptr

	hwndMain   uintptr
	hwndURL    uintptr
	hwndConns  uintptr
	hwndGrab   uintptr
	hwndQual   uintptr
	hwndFolder uintptr
	hwndBtn    uintptr
	hwndStatus uintptr

	qualityItems = []string{"best", "1080p", "720p", "480p", "360p", "audio"}

	appMgr  *Manager
	appConn int
	appMin  int64

	prevSample = map[string]struct {
		d int64
		t time.Time
	}{}
)

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func getText(h uintptr) string {
	n, _, _ := pGetWinTextLenW.Call(h)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func setText(h uintptr, s string) {
	pSetWindowTextW.Call(h, uintptr(unsafe.Pointer(u16(s))))
}

func makeFont(height int32, weight uintptr, pitch uintptr, face string) uintptr {
	h, _, _ := pCreateFontW.Call(uintptr(height), 0, 0, 0, weight, 0, 0, 0,
		1 /*DEFAULT_CHARSET*/, 0, 0, cleartype, pitch, uintptr(unsafe.Pointer(u16(face))))
	return h
}

func createControl(parent uintptr, class, text string, style uint32, id uintptr, font uintptr) uintptr {
	h, _, _ := pCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(text))),
		uintptr(style), 0, 0, 10, 10, parent, id, hInst, 0)
	pSendMessageW.Call(h, wmSetFont, font, 1)
	return h
}

func layout() {
	var r rectW
	pGetClientRect.Call(hwndMain, uintptr(unsafe.Pointer(&r)))
	w, h := int(r.right), int(r.bottom)
	mv := func(hc uintptr, x, y, cw, ch int) {
		pMoveWindow.Call(hc, uintptr(x), uintptr(y), uintptr(cw), uintptr(ch), 1)
	}
	top := headerH + 10
	mv(hwndURL, 14, top, w-176, 26)
	mv(hwndBtn, w-150, top-1, 136, 28)
	mv(hwndConns, 14, top+36, 54, 24)
	mv(hwndGrab, 78, top+37, 110, 22)
	mv(hwndQual, 196, top+36, 110, 200) // height = dropdown list extent
	mv(hwndFolder, 314, top+36, w-328, 24)
	mv(hwndStatus, 14, top+72, w-28, h-(top+72)-12)
}

func startDownload() {
	raw := strings.TrimSpace(getText(hwndURL))
	urls := strings.Fields(raw)
	if len(urls) == 0 {
		return
	}
	conns := appConn
	if c, err := strconv.Atoi(strings.TrimSpace(getText(hwndConns))); err == nil && c >= 1 && c <= 32 {
		conns = c
	}
	folder := strings.TrimSpace(getText(hwndFolder))
	checked, _, _ := pSendMessageW.Call(hwndGrab, bmGetCheck, 0, 0)
	if checked == bstChecked {
		quality := ""
		if sel, _, _ := pSendMessageW.Call(hwndQual, cbGetCurSel, 0, 0); int(sel) >= 0 && int(sel) < len(qualityItems) {
			quality = qualityItems[sel]
		}
		appMgr.grabAndAdd(urls[0], folder, quality, conns) // auto-detects playlists
		setText(hwndURL, "")
		return
	}
	out := ""
	if folder != "" {
		out = filepath.Join(folder, urlBaseName(urls[0]))
	}
	appMgr.add(urls, out, conns, appMin, "", "")
	setText(hwndURL, "")
}

func refreshStatus() {
	var b strings.Builder
	fmt.Fprintf(&b, "%-30s %-10s %6s %16s %11s\r\n", "file", "status", "pct", "size", "speed")
	fmt.Fprintf(&b, "%s\r\n", strings.Repeat("─", 78))
	now := time.Now()
	var aggDone, aggTotal uint64
	var running, errored int
	for _, s := range appMgr.stats() {
		if s.Status == "running" || s.Status == "queued" {
			running++
		}
		if s.Status == "error" || s.Verify == "bad" {
			errored++
		}
		if s.Size > 0 {
			aggTotal += uint64(s.Size)
			d := s.Downloaded
			if d > s.Size {
				d = s.Size
			}
			aggDone += uint64(d)
		}
		pct := 0.0
		if s.Size > 0 {
			pct = float64(s.Downloaded) / float64(s.Size) * 100
		}
		speed := ""
		if p, ok := prevSample[s.Out]; ok && now.After(p.t) {
			bps := float64(s.Downloaded-p.d) / now.Sub(p.t).Seconds()
			if s.Status == "running" && bps > 0 {
				speed = humanBytes(int64(bps)) + "/s"
			}
		}
		prevSample[s.Out] = struct {
			d int64
			t time.Time
		}{s.Downloaded, now}
		st := s.Status
		if s.Verify != "" {
			st = s.Verify
		}
		name := s.Out
		if len([]rune(name)) > 30 {
			r := []rune(name)
			name = "…" + string(r[len(r)-29:])
		}
		size := humanBytes(s.Downloaded)
		if s.Size > 0 {
			size += "/" + humanBytes(s.Size)
		}
		fmt.Fprintf(&b, "%-30s %-10s %5.1f%% %16s %11s\r\n", name, st, pct, size, speed)
		if s.Err != "" {
			fmt.Fprintf(&b, "    ! %s\r\n", s.Err)
		}
	}
	setText(hwndStatus, b.String())

	// taskbar progress + tray tooltip reflect aggregate state
	switch {
	case errored > 0 && running == 0:
		taskbarSetState(hwndMain, tbpfError)
		taskbarSetProgress(hwndMain, 1, 1)
	case running == 0:
		taskbarSetState(hwndMain, tbpfNoProgress)
	case aggTotal == 0:
		taskbarSetState(hwndMain, tbpfIndeterminate)
	default:
		taskbarSetState(hwndMain, tbpfNormal)
		taskbarSetProgress(hwndMain, aggDone, aggTotal)
	}
	tip := "SegGet — idle"
	if running > 0 {
		pct := 0.0
		if aggTotal > 0 {
			pct = float64(aggDone) / float64(aggTotal) * 100
		}
		tip = fmt.Sprintf("SegGet — %d active, %.0f%%", running, pct)
	}
	trayUpdateTip(tip)

	// one-shot "all done" balloon when work drains
	if running == 0 && lastRunning > 0 {
		done := 0
		for _, s := range appMgr.stats() {
			if s.Status == "done" {
				done++
			}
		}
		trayBalloon("SegGet", fmt.Sprintf("Downloads finished (%d complete%s)",
			done, map[bool]string{true: fmt.Sprintf(", %d failed", errored)}[errored > 0]))
	}
	lastRunning = running
}

var lastRunning int

func paintHeader(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc rectW
	pGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

	// gradient header band
	verts := [2]triVertex{
		{0, 0, gR1, gG1, gB1, 0},
		{rc.right, headerH, gR2, gG2, gB2, 0},
	}
	gr := gradientRect{0, 1}
	pGradientFill.Call(hdc, uintptr(unsafe.Pointer(&verts[0])), 2, uintptr(unsafe.Pointer(&gr)), 1, 0)

	pSetBkMode.Call(hdc, transparent)
	// brand title
	pSelectObject.Call(hdc, fontTitle)
	pSetTextColor.Call(hdc, cBtnTxt)
	tr := rectW{18, 4, rc.right - 10, 34}
	pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16("⚡ SegGet"))), ^uintptr(0),
		uintptr(unsafe.Pointer(&tr)), dtLeft|dtSingleLine|dtVCenter)
	// subtitle / personal brand
	pSelectObject.Call(hdc, fontSub)
	pSetTextColor.Call(hdc, rgb(235, 240, 255))
	sr := rectW{20, 32, rc.right - 10, headerH - 2}
	pDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16("nhatt’s turbo download accelerator  ·  videos  ·  playlists  ·  all platforms"))), ^uintptr(0),
		uintptr(unsafe.Pointer(&sr)), dtLeft|dtSingleLine|dtVCenter)

	pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func drawButton(lparam uintptr) {
	dis := (*drawItemStruct)(unsafe.Pointer(lparam))
	pFillRect.Call(dis.hDC, uintptr(unsafe.Pointer(&dis.rcItem)), btnBrush)
	pSetBkMode.Call(dis.hDC, transparent)
	pSelectObject.Call(dis.hDC, fontUI)
	pSetTextColor.Call(dis.hDC, cBtnTxt)
	rc := dis.rcItem
	pDrawTextW.Call(dis.hDC, uintptr(unsafe.Pointer(u16("⬇  Download"))), ^uintptr(0),
		uintptr(unsafe.Pointer(&rc)), dtCenter|dtSingleLine|dtVCenter)
}

func ctlColor(wparam uintptr, onInput bool) uintptr {
	pSetTextColor.Call(wparam, cText)
	if onInput {
		pSetBkColor.Call(wparam, cInput)
		return inputBrush
	}
	pSetBkColor.Call(wparam, cBg)
	return bgBrush
}

// loadAppIcon loads the embedded RT_GROUP_ICON (baked in via rsrc .syso) at a
// given pixel size; returns 0 if unavailable (caller falls back to IDI_APPLICATION).
func loadAppIcon(cx int) uintptr {
	h, _, _ := pLoadImageW.Call(hInst, uintptr(rtGroupIconOrd), imageIcon,
		uintptr(cx), uintptr(cx), lrShared)
	return h
}

func applyWindowIcons(hwnd uintptr) {
	big := loadAppIcon(32)
	small := loadAppIcon(16)
	if big != 0 {
		pSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
	}
	if small != 0 {
		pSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
	}
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	add := func(id uintptr, text string) {
		pAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(u16(text))))
	}
	add(menuShow, "Show SegGet")
	add(menuOpen, "Open download folder")
	pAppendMenuW.Call(menu, mfSepar, 0, 0)
	add(menuStop, "Stop all downloads")
	pAppendMenuW.Call(menu, mfSepar, 0, 0)
	add(menuQuit, "Quit")

	var pt pointW
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// required so the menu dismisses correctly when clicking elsewhere
	pSetForegroundWindow.Call(hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmRight|tpmReturn,
		uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	handleMenuCommand(hwnd, uint32(cmd))
}

func openDownloadFolder() {
	dir := strings.TrimSpace(getText(hwndFolder))
	if dir == "" {
		dir = appMgr.lastDir()
	}
	if dir == "" {
		dir = defaultDownloadDir()
	}
	pShellExecuteW.Call(0,
		uintptr(unsafe.Pointer(u16("open"))),
		uintptr(unsafe.Pointer(u16(dir))), 0, 0, uintptr(swShow))
}

func handleMenuCommand(hwnd uintptr, cmd uint32) {
	switch cmd {
	case menuShow:
		pShowWindow.Call(hwnd, swRestore)
		pSetForegroundWindow.Call(hwnd)
	case menuOpen:
		openDownloadFolder()
	case menuStop:
		appMgr.stopAll()
		trayBalloon("SegGet", "All active downloads stopped.")
	case menuQuit:
		trayDelete()
		pPostQuitMessage.Call(0)
	}
}

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCommand:
		id := uint16(wparam & 0xffff)
		if id == btnID {
			startDownload()
			return 0
		}
		if id == menuShow || id == menuOpen || id == menuStop || id == menuQuit {
			handleMenuCommand(hwnd, uint32(id))
			return 0
		}
	case wmDrawItem:
		if wparam == btnID {
			drawButton(lparam)
			return 1
		}
	case wmPaint:
		paintHeader(hwnd)
		return 0
	case wmCtlColorEdit:
		return ctlColor(wparam, true)
	case wmCtlColorStatic:
		return ctlColor(wparam, lparam == hwndStatus)
	case wmCtlColorBtn:
		return ctlColor(wparam, false)
	case wmTimer:
		refreshStatus()
		return 0
	case wmTrayIcon:
		switch lparam {
		case wmLButtonDblClk, 0x0202 /*WM_LBUTTONUP*/ :
			pShowWindow.Call(hwnd, swRestore)
			pSetForegroundWindow.Call(hwnd)
		case wmRButtonUp:
			showTrayMenu(hwnd)
		}
		return 0
	case wmSize:
		if wparam == sizeMin {
			pShowWindow.Call(hwnd, swHide) // minimize to tray
			trayBalloon("SegGet", "Still running in the tray — double-click to restore.")
			return 0
		}
		layout()
		pInvalidateRect.Call(hwnd, 0, 1)
		return 0
	case wmDestroy:
		trayDelete()
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func launchApp(m *Manager, defConns int, defMin int64) error {
	runtime.LockOSThread()
	appMgr, appConn, appMin = m, defConns, defMin

	hInst, _, _ = pGetModuleHandleW.Call(0)
	fontTitle = makeFont(-24, fwBold, 0, "Segoe UI")
	fontSub = makeFont(-14, fwNormal, 0, "Segoe UI")
	fontUI = makeFont(-17, fwSemi, 0, "Segoe UI")
	fontMono = makeFont(-16, fwNormal, fixedPitch, "Consolas")
	bgBrush, _, _ = pCreateSolidBrush.Call(cBg)
	inputBrush, _, _ = pCreateSolidBrush.Call(cInput)
	btnBrush, _, _ = pCreateSolidBrush.Call(cBtn)
	cursor, _, _ := pLoadCursorW.Call(0, idcArrow)

	className := u16("SegGetWindow")
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(wndProc),
		hInstance:     hInst,
		hCursor:       cursor,
		hbrBackground: bgBrush,
		lpszClassName: className,
	}
	if ret, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); ret == 0 {
		return fmt.Errorf("RegisterClassEx: %v", err)
	}

	hwndMain, _, _ = pCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(u16("SegGet — nhatt’s download accelerator"))),
		uintptr(wsOverlapped), 0x80000000, 0x80000000, 820, 520, 0, 0, hInst, 0)
	if hwndMain == 0 {
		return fmt.Errorf("CreateWindowEx failed")
	}

	hwndURL = createControl(hwndMain, "EDIT", "", wsChild|wsVisible|wsBorder|wsTabstop|esAutoHScr, 1, fontUI)
	hwndBtn = createControl(hwndMain, "BUTTON", "Download", wsChild|wsVisible|wsTabstop|bsOwnerDraw, btnID, fontUI)
	hwndConns = createControl(hwndMain, "EDIT", strconv.Itoa(defConns), wsChild|wsVisible|wsBorder|wsTabstop, 2, fontUI)
	hwndGrab = createControl(hwndMain, "BUTTON", "Grab video", wsChild|wsVisible|wsTabstop|bsAutoCheckbox, 5, fontUI)
	hwndQual = createControl(hwndMain, "COMBOBOX", "", wsChild|wsVisible|wsTabstop|wsVScroll|cbsDropdownList, 6, fontUI)
	for _, q := range qualityItems {
		pSendMessageW.Call(hwndQual, cbAddString, 0, uintptr(unsafe.Pointer(u16(q))))
	}
	pSendMessageW.Call(hwndQual, cbSetCurSel, 0, 0) // default "best"
	hwndFolder = createControl(hwndMain, "EDIT", defaultDownloadDir(), wsChild|wsVisible|wsBorder|wsTabstop|esAutoHScr, 3, fontUI)
	hwndStatus = createControl(hwndMain, "EDIT", "", wsChild|wsVisible|wsBorder|wsVScroll|esMultiline|esReadonly|esAutoVScr, 4, fontMono)

	applyWindowIcons(hwndMain)
	taskbarInit()
	trayAdd(hwndMain, "SegGet — idle")

	layout()
	pSetTimer.Call(hwndMain, 1, 500, 0)
	pShowWindow.Call(hwndMain, swShow)
	pUpdateWindow.Call(hwndMain)

	var m2 msgW
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m2)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m2)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m2)))
	}
	return nil
}

func defaultDownloadDir() string {
	if up := os.Getenv("USERPROFILE"); up != "" {
		return filepath.Join(up, "Downloads")
	}
	return "."
}
