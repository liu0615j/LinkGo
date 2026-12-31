//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"linkgo/internal/appcore"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows/registry"
)

// Windows 独立窗口：用系统 WebView2 Runtime 在自己的窗口里显示面板，
// 不打开 Edge 浏览器，所以没有地址栏、搜索框、头像和热搜。
// 面板仍是本机 127.0.0.1 服务，节点/设置仍在原数据目录；
// WebView2 自己的缓存单独放在数据目录 webview2 子目录，不碰 state.json。

const (
	wmMove         = 0x0003
	wmSize         = 0x0005
	wmClose        = 0x0010
	wmExitSizeMove = 0x0232
	sizeRestored   = 0
	wsThickFrame   = 0x00040000
	wsMaximizeBox  = 0x00010000
	gwlStyle       = -16
	wmSetIcon      = 0x0080
	swHide         = 0
	swShow         = 5
	swRestore      = 9
	iconSmall      = 0
	iconBig        = 1
	smCXScreen     = 0
	smCYScreen     = 1
	mbYesNo        = 0x00000004
	mbYesNoCancel  = 0x00000003
	mbIconQuestion = 0x00000020
	idYes          = 6
	idNo           = 7
)

var (
	procSetWindowLongPtrW = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW   = user32.NewProc("CallWindowProcW")
	procShowWindow        = user32.NewProc("ShowWindow")
	procSetForegroundWin  = user32.NewProc("SetForegroundWindow")
	procIsIconic          = user32.NewProc("IsIconic")
	procPostMessageW      = user32.NewProc("PostMessageW")
	procSendMessageW      = user32.NewProc("SendMessageW")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procGetWindowRect     = user32.NewProc("GetWindowRect")
	procIsZoomed          = user32.NewProc("IsZoomed")
	procGetWindowLongPtrW = user32.NewProc("GetWindowLongPtrW")
	procSetWindowPos      = user32.NewProc("SetWindowPos")
	shell32               = syscall.NewLazyDLL("shell32.dll")
	procExtractIconExW    = shell32.NewProc("ExtractIconExW")
)

type panelWindow interface {
	Run() error
	Show()
	Terminate()
}

func nativePanelSupported() bool { return true }

type nativePanelWindow struct {
	url     string
	dataDir string
	onExit  func()

	view     webview2.WebView
	hwnd     uintptr
	orig     uintptr
	exiting  atomic.Bool
	pending  atomic.Bool
	lastSave time.Time
}

func newPanelWindow(url, dataDir string, onExit func()) (panelWindow, error) {
	if !webView2RuntimeInstalled() {
		return nil, fmt.Errorf("这台电脑缺少 Microsoft WebView2 Runtime，独立窗口打不开")
	}
	return &nativePanelWindow{url: url, dataDir: dataDir, onExit: onExit}, nil
}

// webView2RuntimeInstalled 只读注册表里的 Runtime 版本，不启动 Edge。
func webView2RuntimeInstalled() bool {
	const client = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	paths := []string{
		`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + client,
		`SOFTWARE\Microsoft\EdgeUpdate\Clients\` + client,
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, path := range paths {
			key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			version, _, err := key.GetStringValue("pv")
			_ = key.Close()
			if err == nil && version != "" && version != "0.0.0.0" {
				return true
			}
		}
	}
	return false
}

func (w *nativePanelWindow) Run() error {
	// WebView2 窗口和消息循环必须在同一条系统线程上。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	dataPath := filepath.Join(w.dataDir, "webview2")
	if err := os.MkdirAll(dataPath, 0o700); err != nil {
		return fmt.Errorf("准备独立窗口数据目录失败：%v", err)
	}
	screenW, _, _ := procGetSystemMetrics.Call(smCXScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCYScreen)
	size := loadWindowSize(w.dataDir, int(screenW), int(screenH))
	width, height := size.Width, size.Height
	hasPos := size.X != nil && size.Y != nil
	view := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  dataPath,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "链行 LinkGo",
			Width:  uint(width),
			Height: uint(height),
			Center: !hasPos,
		},
	})
	if view == nil {
		return fmt.Errorf("独立窗口创建失败")
	}
	w.view = view
	w.hwnd = uintptr(view.Window())
	if hasPos {
		// 恢复上次位置（SWP_NOZORDER | SWP_SHOWWINDOW）。
		_, _, _ = procSetWindowPos.Call(w.hwnd, 0,
			uintptr(int64(*size.X)), uintptr(int64(*size.Y)),
			uintptr(width), uintptr(height), 0x0004|0x0040)
	}
	w.setExeIcon()
	// 四边和右下角都能拖：确保可调边框样式在，最小 560x440。
	styleIndex := int64(gwlStyle) // GWL_STYLE = -16
	style, _, _ := procGetWindowLongPtrW.Call(w.hwnd, uintptr(styleIndex))
	_, _, _ = procSetWindowLongPtrW.Call(w.hwnd, uintptr(styleIndex),
		style|wsThickFrame|wsMaximizeBox)
	view.SetSize(minWindowWidth, minWindowHeight, webview2.HintMin)

	// 拦截右上角 X：退出、隐藏后台继续连接、或取消关闭。
	callback := syscall.NewCallback(w.windowProc)
	orig, _, _ := procSetWindowLongPtrW.Call(w.hwnd, uintptr(^uintptr(3)), callback) // GWLP_WNDPROC = -4
	w.orig = orig

	view.Navigate(w.url)
	if w.exiting.Load() {
		w.postClose()
	} else if w.pending.Swap(false) {
		w.showNow()
	}
	view.Run()
	if w.hwnd != 0 {
		_, _, _ = procDestroyWindow.Call(w.hwnd)
	}
	return nil
}

func (w *nativePanelWindow) setExeIcon() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exePtr, err := syscall.UTF16PtrFromString(exe)
	if err != nil {
		return
	}
	var large, small uintptr
	_, _, _ = procExtractIconExW.Call(
		uintptr(unsafe.Pointer(exePtr)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if large != 0 {
		_, _, _ = procSendMessageW.Call(w.hwnd, wmSetIcon, iconBig, large)
	}
	if small != 0 {
		_, _, _ = procSendMessageW.Call(w.hwnd, wmSetIcon, iconSmall, small)
	}
}

func (w *nativePanelWindow) windowProc(hwnd, msg, wp, lp uintptr) uintptr {
	// 拖动改大小时记住尺寸（节流写盘）；拖完再存一次确保是最终大小。
	if (msg == wmSize && wp == sizeRestored) || msg == wmMove {
		if time.Since(w.lastSave) > 500*time.Millisecond {
			w.saveCurrentSize()
		}
	}
	if msg == wmExitSizeMove {
		w.saveCurrentSize()
	}
	if msg == wmClose && !w.exiting.Load() {
		w.saveCurrentSize()
		answer := messageBox(hwnd, "链行 LinkGo",
			"关闭窗口后如何处理？\n\n"+
				"选「是」：退出程序，断开连接并恢复系统代理。\n"+
				"选「否」：隐藏窗口，程序在后台继续连接；再次双击程序即可唤回窗口。\n"+
				"选「取消」：不关闭，继续看这个窗口。",
			mbYesNoCancel|mbIconQuestion)
		switch answer {
		case idYes:
			w.exiting.Store(true)
			if w.onExit != nil {
				go w.onExit()
			}
			return 0
		case idNo:
			w.saveCurrentSize()
			_, _, _ = procShowWindow.Call(hwnd, swHide)
			return 0
		default:
			return 0
		}
	}
	if w.orig != 0 {
		r, _, _ := procCallWindowProcW.Call(w.orig, hwnd, msg, wp, lp)
		return r
	}
	return 0
}

func messageBox(owner uintptr, title, msg string, flags uintptr) uintptr {
	t, err1 := syscall.UTF16PtrFromString(title)
	m, err2 := syscall.UTF16PtrFromString(msg)
	if err1 != nil || err2 != nil {
		return 0
	}
	r, _, _ := procMessageBoxW.Call(owner,
		uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)),
		flags|mbSetForegrnd|mbTopMost)
	return r
}

// confirmRestartExisting 在新版双击时发现旧版/无窗口实例占着面板端口，
// 先问清再退出旧实例；数据目录不变，节点和设置不会丢。
func confirmRestartExisting(oldVersion string, older bool) bool {
	var msg string
	if older {
		msg = fmt.Sprintf("检测到旧版链行 LinkGo %s 正在运行。\n\n"+
			"点「是」：退出旧版，打开新版 %s 的独立窗口。\n"+
			"原来的订阅、节点和设置都保留，不用重新导入；当前连接会先断开，新版打开后点连接即可（开了自动连接会自动连）。\n\n"+
			"点「否」：不打开新版，继续用旧版。", oldVersion, appcore.AppVersion)
	} else {
		msg = fmt.Sprintf("链行 LinkGo %s 已在后台运行，但独立窗口没有打开。\n\n"+
			"点「是」：重新打开程序并显示独立窗口。原来的订阅、节点和设置都保留；当前连接会先断开。\n\n"+
			"点「否」：保持后台运行，不打开窗口。", oldVersion)
	}
	return messageBox(0, "链行 LinkGo", msg, mbYesNo|mbIconQuestion) == idYes
}

func (w *nativePanelWindow) Show() {
	if w.view == nil {
		w.pending.Store(true)
		return
	}
	w.view.Dispatch(w.showNow)
}

func (w *nativePanelWindow) showNow() {
	if w.hwnd == 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(w.hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(w.hwnd, swShow)
	}
	_, _, _ = procSetForegroundWin.Call(w.hwnd)
}

func (w *nativePanelWindow) Terminate() {
	w.saveCurrentSize()
	w.exiting.Store(true)
	w.postClose()
}

// saveCurrentSize 把当前正常窗口大小和位置存到 window-size.json；
// 最大化/最小化时不存，保留上次正常大小，下次打开还是那个大小。
func (w *nativePanelWindow) saveCurrentSize() {
	if w.hwnd == 0 {
		return
	}
	if zoomed, _, _ := procIsZoomed.Call(w.hwnd); zoomed != 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
		return
	}
	var rect struct{ Left, Top, Right, Bottom int32 }
	r, _, _ := procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&rect)))
	if r == 0 {
		return
	}
	x, y := int(rect.Left), int(rect.Top)
	size := windowSize{
		Width:  int(rect.Right - rect.Left),
		Height: int(rect.Bottom - rect.Top),
		X:      &x,
		Y:      &y,
	}
	if err := saveWindowSize(w.dataDir, size); err == nil {
		w.lastSave = time.Now()
	}
}

func (w *nativePanelWindow) postClose() {
	if w.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(w.hwnd, wmClose, 0, 0)
	}
}
