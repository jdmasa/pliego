//go:build windows

// The desktop window (docs/desktop.md): a WebView2 window showing the local server's UI, instead of a browser tab.
// One process per user (a second start brings the open window to the front). Closing the window first saves
// what the editor still has to save and asks when an export is running (closeJS), then the server stops.

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

// The webview must live on the main OS thread (the one that runs main's init).
func init() { runtime.LockOSThread() }

const windowTitle = "Pliego"

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procCreateMutexW        = kernel32.NewProc("CreateMutexW")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
	procSetWindowLongPtrW   = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW     = user32.NewProc("CallWindowProcW")
	procPostMessageW        = user32.NewProc("PostMessageW")
)

const (
	errorAlreadyExists = 183
	gwlpWndProc        = ^uintptr(3) // -4
	wmClose            = 0x0010
	swRestore          = 9
	swMaximize         = 3
	mbIconError        = 0x10
)

var errNoWebView = errors.New("the Microsoft Edge WebView2 Runtime is not installed")

// windowSupported reports whether this build can open a desktop window.
func windowSupported() bool { return true }

// singleInstance returns false when another Pliego window is already open; it then brings that window to the
// front. The named mutex lives as long as this process.
func singleInstance() bool {
	name, _ := syscall.UTF16PtrFromString(`Local\Pliego-Desktop-Window`)
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h != 0 && err != syscall.Errno(errorAlreadyExists) {
		return true
	}
	if t, e := syscall.UTF16PtrFromString(windowTitle); e == nil {
		if hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(t))); hwnd != 0 {
			if ic, _, _ := procIsIconic.Call(hwnd); ic != 0 {
				procShowWindow.Call(hwnd, swRestore)
			}
			procSetForegroundWindow.Call(hwnd)
		}
	}
	return false
}

// showError shows a message box (the GUI build has no console).
func showError(msg string) {
	t, _ := syscall.UTF16PtrFromString(windowTitle)
	m, _ := syscall.UTF16PtrFromString(msg)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), mbIconError)
}

// closeJS runs when the user closes the window. It saves what the editor still has to save (at most 10 s), lets
// the page's own "leave the page?" checks speak (an export running, changes that could not be saved), and then
// lets the page say goodbye (pagehide releases the edit session and cancels an export) before quitting.
const closeJS = `(async () => {
  if (globalThis.__pliegoClosing) return;
  globalThis.__pliegoClosing = true;
  try {
    const ca = (localStorage.getItem('pliego.lang') || 'ca') === 'ca';
    const ed = globalThis.__pliegoEditor;
    if (ed && typeof ed.flush === 'function') {
      await Promise.race([ed.flush().catch(() => false), new Promise((r) => setTimeout(r, 10000))]);
    }
    const ev = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(ev);
    if (ev.defaultPrevented && !confirm(ca
      ? 'Encara hi ha feina en curs (canvis per desar o una exportació). Vols tancar Pliego igualment?'
      : 'Work is still in progress (changes to save or an export). Close Pliego anyway?')) { window.pliegoCloseCancelled(); return; }
    window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: false }));
  } catch (e) { console.error(e); } finally { globalThis.__pliegoClosing = false; }
  await new Promise((r) => setTimeout(r, 150)); // let keepalive requests leave
  window.pliegoQuit();
})()`

// openWindow shows url in a desktop window and returns when the user has closed it.
func openWindow(url string) error {
	dataDir := ""
	if d, err := os.UserConfigDir(); err == nil {
		dataDir = filepath.Join(d, "pliego", "webview2")
	}
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     os.Getenv("PLIEGO_DEBUG") == "1",
		DataPath:  dataDir,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: windowTitle, Width: 1440, Height: 900, Center: true,
			IconId: 1, // the app icon in the exe's resources (winres/winres.json, RT_GROUP_ICON #1)
		},
	})
	if w == nil {
		return errNoWebView
	}
	defer w.Destroy()
	hwnd := uintptr(w.Window())

	var quitting atomic.Bool
	var firstClose atomic.Int64 // unix ns of an unanswered close: closing again 15 s later forces it (a hung page)
	w.Bind("pliegoCloseCancelled", func() { firstClose.Store(0) })
	// Closing asks the page first (closeJS); the page calls pliegoQuit when it is done.
	w.Bind("pliegoQuit", func() {
		quitting.Store(true)
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	})
	var orig uintptr
	proc := syscall.NewCallback(func(h, msg, wp, lp uintptr) uintptr {
		if msg == wmClose && !quitting.Load() {
			t0 := firstClose.Load()
			if t0 == 0 || time.Since(time.Unix(0, t0)) < 15*time.Second {
				if t0 == 0 {
					firstClose.Store(time.Now().UnixNano())
				}
				w.Eval(closeJS)
				return 0
			}
		}
		r, _, _ := procCallWindowProcW.Call(orig, h, msg, wp, lp)
		return r
	})
	orig, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlpWndProc, proc)

	procShowWindow.Call(hwnd, swMaximize)
	w.Navigate(url)
	w.Run()
	return nil
}
