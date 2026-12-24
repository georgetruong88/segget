//go:build windows

// Tray icon (Shell_NotifyIcon) + taskbar progress (ITaskbarList3 COM), both via
// direct syscall — no CGO, no third-party packages.
package main

import (
	"syscall"
	"unsafe"
)

var (
	shell32 = syscall.NewLazyDLL("shell32.dll")
	ole32   = syscall.NewLazyDLL("ole32.dll")

	pShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	pExtractIconW     = shell32.NewProc("ExtractIconW")
	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance = ole32.NewProc("CoCreateInstance")

	pLoadIconW = user32.NewProc("LoadIconW")
)

// ---- Tray icon (Shell_NotifyIcon) ----

const (
	nimAdd      = 0x0
	nimModify   = 0x1
	nimDelete   = 0x2
	nifMessage  = 0x1
	nifIcon     = 0x2
	nifTip      = 0x4
	nifInfo     = 0x10
	wmTrayIcon  = 0x0400 + 1 // WM_APP+1
	idiApp      = 32512      // IDI_APPLICATION
	trayIconUID = 1
)

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeout         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

var trayNID notifyIconData

func copyU16(dst []uint16, s string) {
	src := syscall.StringToUTF16(s)
	n := len(src)
	if n > len(dst) {
		n = len(dst)
		src[n-1] = 0
	}
	copy(dst[:n], src[:n])
}

func trayAdd(hwnd uintptr, tip string) {
	icon := loadAppIcon(16) // embedded branded icon
	if icon == 0 {
		icon, _, _ = pLoadIconW.Call(0, uintptr(idiApp))
	}
	trayNID = notifyIconData{
		cbSize:           uint32(unsafe.Sizeof(trayNID)),
		hWnd:             hwnd,
		uID:              trayIconUID,
		uFlags:           nifMessage | nifIcon | nifTip,
		uCallbackMessage: wmTrayIcon,
		hIcon:            icon,
	}
	copyU16(trayNID.szTip[:], tip)
	pShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&trayNID)))
}

func trayUpdateTip(tip string) {
	trayNID.uFlags = nifMessage | nifIcon | nifTip
	copyU16(trayNID.szTip[:], tip)
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&trayNID)))
}

func trayBalloon(title, msg string) {
	nid := trayNID
	nid.uFlags = nifInfo
	copyU16(nid.szInfoTitle[:], title)
	copyU16(nid.szInfo[:], msg)
	nid.dwInfoFlags = 0
	pShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func trayDelete() {
	pShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&trayNID)))
}

// ---- Taskbar progress (ITaskbarList3) ----

// Taskbar progress states.
const (
	tbpfNoProgress    = 0x0
	tbpfIndeterminate = 0x1
	tbpfNormal        = 0x2
	tbpfError         = 0x4
	tbpfPaused        = 0x8
)

// CLSID_TaskbarList {56FDF344-FD6D-11d0-958A-006097C9A090}
var clsidTaskbarList = guid{0x56FDF344, 0xFD6D, 0x11d0, [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}}

// IID_ITaskbarList3 {EA1AFB91-9E28-4B86-90E9-9E9F8A5EEFAF}
var iidTaskbarList3 = guid{0xEA1AFB91, 0x9E28, 0x4B86, [8]byte{0x90, 0xE9, 0x9E, 0x9F, 0x8A, 0x5E, 0xEF, 0xAF}}

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// ITaskbarList3 vtable layout (only the slots we call).
type iTaskbarList3Vtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	HrInit         uintptr // ITaskbarList
	AddTab         uintptr
	DeleteTab      uintptr
	ActivateTab    uintptr
	SetActiveAlt   uintptr
	MarkFullscreenWindow uintptr // ITaskbarList2
	SetProgressValue     uintptr // ITaskbarList3
	SetProgressState     uintptr
	// ... more methods we don't use
}

type iTaskbarList3 struct{ vtbl *iTaskbarList3Vtbl }

var taskbar *iTaskbarList3

const (
	coinitApartment = 0x2
	clsctxInproc    = 0x1
)

// taskbarInit must run on the UI (COM-STA) thread.
func taskbarInit() {
	pCoInitializeEx.Call(0, coinitApartment)
	var p *iTaskbarList3
	r, _, _ := pCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidTaskbarList)), 0, clsctxInproc,
		uintptr(unsafe.Pointer(&iidTaskbarList3)), uintptr(unsafe.Pointer(&p)))
	if int32(r) < 0 || p == nil {
		return
	}
	// HrInit()
	syscall.SyscallN(p.vtbl.HrInit, uintptr(unsafe.Pointer(p)))
	taskbar = p
}

func taskbarSetProgress(hwnd uintptr, completed, total uint64) {
	if taskbar == nil {
		return
	}
	syscall.SyscallN(taskbar.vtbl.SetProgressValue,
		uintptr(unsafe.Pointer(taskbar)), hwnd, uintptr(completed), uintptr(total))
}

func taskbarSetState(hwnd uintptr, state int) {
	if taskbar == nil {
		return
	}
	syscall.SyscallN(taskbar.vtbl.SetProgressState,
		uintptr(unsafe.Pointer(taskbar)), hwnd, uintptr(state))
}
