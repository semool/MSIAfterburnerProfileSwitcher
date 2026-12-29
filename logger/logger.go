//go:build windows

package logger

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"MSIAfterburnerProfileSwitcher/trayicon"
	"golang.org/x/sys/windows"
)

const (
	windowWide     = 1024
	windowHeight   = 768
	fontName       = "Consolas"
	fontSize       = -15
	wmDestroy      = 0x0002
	wmSetFont      = 0x0030
	wmSetIcon      = 0x0080
	wmCtlColorEdit = 0x0133
	wmAppFlush     = 0x8001
	wmAppFocus     = 0x8002
)

var (
	// Both the log and shared window state are protected by this mutex.
	logMutex     sync.Mutex
	logBuffer    bytes.Buffer
	logWindow    uintptr
	opening      bool
	flushPending bool

	// The following fields belong exclusively to the locked window thread.
	editWindow      uintptr
	backgroundBrush uintptr
	logOffset       int

	gdi32                   = windows.NewLazySystemDLL("gdi32.dll")
	user32                  = windows.NewLazySystemDLL("user32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procSendMessage         = user32.NewProc("SendMessageW")
	procPostMessage         = user32.NewProc("PostMessageW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procDefWindowProc       = user32.NewProc("DefWindowProcW")
	procGetTextLength       = user32.NewProc("GetWindowTextLengthW")
	procSetTextColor        = gdi32.NewProc("SetTextColor")
	procSetBkColor          = gdi32.NewProc("SetBkColor")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procRegisterClass       = user32.NewProc("RegisterClassW")
	procUnregisterClass     = user32.NewProc("UnregisterClassW")
	procCreateWindow        = user32.NewProc("CreateWindowExW")
	procGetMessage          = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessage     = user32.NewProc("DispatchMessageW")
)

// Construct only one Go callback for all log-window lifetimes.
var windowProcedure = windows.NewCallback(logWindowProc)

type message struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             struct{ X, Y int32 }
	Private        uint32
}

type windowClass struct {
	Style                              uint32
	WndProc                            uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
}

type winLogWriter struct{}

func (winLogWriter) Write(p []byte) (int, error) {
	logMutex.Lock()
	defer logMutex.Unlock()
	logBuffer.Write(p)
	if logWindow != 0 && !flushPending {
		// Queue a single asynchronous notification; no synchronous cross-thread
		// calls and no dropped lines even when hundreds of messages arrive.
		ret, _, _ := procPostMessage.Call(logWindow, wmAppFlush, 0, 0)
		flushPending = ret != 0
	}
	return len(p), nil
}

func InitLogger() { log.SetOutput(io.MultiWriter(winLogWriter{}, os.Stdout)) }

// The edit control is touched only by its owner thread.
func flushLog() {
	logMutex.Lock()
	text := string(logBuffer.Bytes()[logOffset:])
	logOffset = logBuffer.Len()
	flushPending = false
	logMutex.Unlock()
	if editWindow == 0 || text == "" {
		return
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	text = strings.ReplaceAll(text, "\x00", "�")
	ptr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	end, _, _ := procGetTextLength.Call(editWindow)
	procSendMessage.Call(editWindow, 0x00B1, end, end)                        // EM_SETSEL
	procSendMessage.Call(editWindow, 0x00C2, 0, uintptr(unsafe.Pointer(ptr))) // EM_REPLACESEL
	procSendMessage.Call(editWindow, 0x00B7, 0, 0)                            // EM_SCROLLCARET
	runtime.KeepAlive(ptr)
}

func logWindowProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmCtlColorEdit:
		procSetTextColor.Call(wparam, 0x00FFFFFF)
		procSetBkColor.Call(wparam, 0x00000000)
		return backgroundBrush
	case wmAppFlush:
		flushLog()
		return 0
	case wmAppFocus:
		procShowWindow.Call(hwnd, 9) // SW_RESTORE (also restores minimized window)
		procSetForegroundWindow.Call(hwnd)
		return 0
	case wmDestroy:
		logMutex.Lock()
		logWindow = 0
		flushPending = false
		logMutex.Unlock()
		editWindow = 0
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
	return ret
}

func OpenOrFocusLogWindow() {
	logMutex.Lock()
	defer logMutex.Unlock()
	if logWindow != 0 {
		procPostMessage.Call(logWindow, wmAppFocus, 0, 0)
		return
	}
	if opening {
		return
	}
	opening = true
	go createLogWindow()
}

func createLogWindow() {
	// Keep the window's message queue bound to this goroutine. Returning
	// while locked terminates the dedicated OS thread, even on an early error.
	runtime.LockOSThread()
	defer func() {
		logMutex.Lock()
		logWindow, opening, flushPending = 0, false, false
		logMutex.Unlock()
	}()
	if err := runLogWindow(); err != nil {
		log.Printf("Unable to open log window: %v", err)
	}
}

func runLogWindow() error {
	brush, _, err := gdi32.NewProc("CreateSolidBrush").Call(0)
	if brush == 0 {
		return fmt.Errorf("CreateSolidBrush: %w", err)
	}
	backgroundBrush = brush
	defer func() { procDeleteObject.Call(brush); backgroundBrush = 0 }()
	className := windows.StringToUTF16Ptr("MSIAfterburnerProfileSwitcherLogWindow")
	instance, _, err := kernel32.NewProc("GetModuleHandleW").Call(0)
	if instance == 0 {
		return fmt.Errorf("GetModuleHandleW: %w", err)
	}
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32512) // shared IDC_ARROW
	wc := windowClass{WndProc: windowProcedure, Instance: instance, Cursor: cursor, ClassName: className}
	atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassW: %w", err)
	}
	defer func() { procUnregisterClass.Call(uintptr(unsafe.Pointer(className)), instance) }()
	style := uintptr(0x00CF0000 &^ (0x00040000 | 0x00010000)) // fixed size
	title := windows.StringToUTF16Ptr("MSI Afterburner Profile Switcher Log")
	hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), style, 200, 200, windowWide, windowHeight, 0, 0, instance, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	// Destroy the window before releasing resources it may still be using.
	var font, icon uintptr
	defer func() {
		// A normally closed window is already destroyed. This also handles
		// initialization or message-loop failures without leaking resources.
		if alive, _, _ := user32.NewProc("IsWindow").Call(hwnd); alive != 0 {
			procDestroyWindow.Call(hwnd)
		}
		if font != 0 {
			procDeleteObject.Call(font)
		}
		if icon != 0 {
			procDestroyIcon.Call(icon)
		}
		editWindow = 0
	}()
	icon = loadWindowIcon()
	if icon != 0 {
		procSendMessage.Call(hwnd, wmSetIcon, 0, icon)
		procSendMessage.Call(hwnd, wmSetIcon, 1, icon)
	}
	editClass := windows.StringToUTF16Ptr("EDIT")
	// Preserve multiline edit control, black/white appearance and fixed size.
	edithwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(editClass)), 0, 0x50210044, 0, 0, windowWide-19, windowHeight-46, hwnd, 0, instance, 0)
	if edithwnd == 0 {
		return fmt.Errorf("CreateWindowExW (edit): %w", err)
	}
	editWindow = edithwnd
	font = createLogFont()
	if font != 0 {
		procSendMessage.Call(editWindow, wmSetFont, font, 1)
	}
	procSendMessage.Call(editWindow, 0x00C5, 0x7FFFFFFE, 0) // EM_SETLIMITTEXT
	logOffset = 0
	logMutex.Lock()
	logWindow = hwnd
	flushPending = false
	logMutex.Unlock()
	flushLog()
	procShowWindow.Call(hwnd, 5)
	user32.NewProc("UpdateWindow").Call(hwnd)
	var msg message
	for {
		ret, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) == -1 {
			return fmt.Errorf("GetMessageW: %w", err)
		}
		if ret == 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	return nil
}

func loadWindowIcon() uintptr {
	file, err := os.CreateTemp("", "msi-profile-switcher-*.ico")
	if err != nil {
		return 0
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(trayicon.IconData)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return 0
	}
	name, err := windows.UTF16PtrFromString(file.Name())
	if err != nil {
		return 0
	}
	icon, _, _ := user32.NewProc("LoadImageW").Call(0, uintptr(unsafe.Pointer(name)), 1, 32, 32, 0x10)
	return icon
}

func createLogFont() uintptr {
	name := windows.StringToUTF16Ptr(fontName)
	height := int32(fontSize)
	font, _, _ := gdi32.NewProc("CreateFontW").Call(uintptr(height), 0, 0, 0, 400, 0, 0, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(name)))
	return font
}
