//go:build windows

package watcher

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	eventSystemForeground  = 0x0003
	eventObjectCreate      = 0x8000
	eventObjectDestroy     = 0x8001
	winEventOutOfContext   = 0x0000
	winEventSkipOwnProcess = 0x0002
)

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowText            = user32.NewProc("GetWindowTextW")
	procGetWindowTextLen         = user32.NewProc("GetWindowTextLengthW")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procSetWinEventHook          = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent           = user32.NewProc("UnhookWinEvent")
	procGetMessage               = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessage          = user32.NewProc("DispatchMessageW")
)

// MSG with the native Windows field sizes/alignment, on both x86 and x64.
type message struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             struct{ X, Y int32 }
	Private        uint32
}

// WatchEvents runs until Windows terminates its message loop or a hook fails.
// signal must be nonblocking: never scan processes or launch Afterburner in a
// WinEvent callback. The OS delivers events on the registering thread.
func WatchEvents(signal func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	callback := windows.NewCallback(func(_ uintptr, event uint32, hwnd uintptr, objectID, childID int32, _ uint32, _ uint32) uintptr {
		if hwnd != 0 && (event == eventSystemForeground || (objectID == 0 && childID == 0)) {
			signal()
		}
		return 0
	})
	flags := uintptr(winEventOutOfContext | winEventSkipOwnProcess)
	foreground, _, err := procSetWinEventHook.Call(eventSystemForeground, eventSystemForeground, 0, callback, 0, 0, flags)
	if foreground == 0 {
		return fmt.Errorf("foreground hook: %w", err)
	}
	defer procUnhookWinEvent.Call(foreground)
	objects, _, err := procSetWinEventHook.Call(eventObjectCreate, eventObjectDestroy, 0, callback, 0, 0, flags)
	if objects == 0 {
		return fmt.Errorf("window create/destroy hook: %w", err)
	}
	defer procUnhookWinEvent.Call(objects)
	// Close the startup race between the first state check and hook registration.
	signal()
	var msg message
	for {
		ret, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(ret) {
		case -1:
			return fmt.Errorf("event message loop: %w", err)
		case 0:
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

type runningProcess struct {
	pid  uint32
	name string
}

func processSnapshot() ([]runningProcess, error) {
	handle, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(handle)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(handle, &entry); err != nil {
		return nil, err
	}
	processes := make([]runningProcess, 0, 256)
	for {
		processes = append(processes, runningProcess{entry.ProcessID, strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))})
		err := windows.Process32Next(handle, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return processes, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// FirstActiveTarget prioritizes the foreground process, then its legacy window
// title, then running background processes, then legacy visible window titles.
// A failed process snapshot is not the same as no active target.
func FirstActiveTarget(overrides map[string]string, previous string) (string, bool, error) {
	targets := makeTargets(overrides)
	if len(targets) == 0 {
		return "", false, nil
	}
	hwnd, _, _ := procGetForegroundWindow.Call()
	var pid uint32
	if hwnd != 0 {
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	}
	processes, err := processSnapshot()
	if err != nil {
		return "", false, fmt.Errorf("process snapshot: %w", err)
	}
	names := make([]string, 0, len(processes))
	for _, p := range processes {
		if pid != 0 && p.pid == pid {
			if key, ok := processTarget(targets, p.name); ok {
				return key, true, nil
			}
		}
		names = append(names, p.name)
	}
	// All .exe targets are explicitly excluded from title comparisons.
	legacy := false
	for _, t := range targets {
		if !t.exactExe {
			legacy = true
			break
		}
	}
	if legacy && hwnd != 0 {
		if key, ok := titleTarget(targets, windowText(hwnd)); ok {
			return key, true, nil
		}
	}
	if key, ok := backgroundTarget(targets, names, previous); ok {
		return key, true, nil
	}
	if legacy {
		if key, ok := visibleWindowTarget(targets); ok {
			return key, true, nil
		}
	}
	return "", false, nil
}

// EnumWindows calls back synchronously. Serialize enumerations and protect
// the shared context, avoiding any Go pointer round-trip through LPARAM.
var (
	enumMu        sync.Mutex
	enumContextMu sync.Mutex
	enumTargets   []target
	enumFound     string
)

var enumCallback = windows.NewCallback(func(hwnd, _ uintptr) uintptr {
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if visible != 0 {
		title := windowText(hwnd)
		enumContextMu.Lock()
		defer enumContextMu.Unlock()
		if key, ok := titleTarget(enumTargets, title); ok {
			enumFound = key
			return 0
		}
	}
	return 1
})

func visibleWindowTarget(targets []target) (string, bool) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumContextMu.Lock()
	enumTargets, enumFound = targets, ""
	enumContextMu.Unlock()
	procEnumWindows.Call(enumCallback, 0)
	enumContextMu.Lock()
	defer enumContextMu.Unlock()
	found := enumFound
	enumTargets, enumFound = nil, ""
	return found, found != ""
}

func windowText(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLen.Call(hwnd)
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	n, _, _ := procGetWindowText.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), length+1)
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
