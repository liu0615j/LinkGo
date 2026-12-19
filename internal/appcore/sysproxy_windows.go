//go:build windows

package appcore

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

// Windows 系统代理：写 HKCU 的 Internet Settings（ProxyEnable/ProxyServer），
// 连接前保存原值，断开/退出恢复原值，并通知 WinINet 刷新。
// 只用标准库 syscall 的 LazyDLL 调 advapi32/wininet，不引入第三方依赖。
// 思路参考家链 platform 层（注册表路径与通知方式），实现为本项目最小版：
// 不处理 PAC（AutoConfigURL 不动）。
// 异常退出（强杀/断电）后的残留恢复在 sysproxy_recovery.go，靠
// CurrentProxy/SetProxyState + 数据目录里的原值备份。
// 本文件只经 Windows 交叉编译+vet，未在 Windows 真机验证（试用版明示）。

const internetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

const (
	regSZ    = 1
	regDWORD = 4

	keyRead  = 0x20019
	keyWrite = 0x20006

	hkeyCurrentUser = 0x80000001

	errorSuccess      = 0
	errorFileNotFound = 2
)

var (
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyEx   = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValue  = advapi32.NewProc("RegQueryValueExW")
	procRegSetValue    = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValue = advapi32.NewProc("RegDeleteValueW")
	procRegCloseKey    = advapi32.NewProc("RegCloseKey")

	wininet               = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOption = wininet.NewProc("InternetSetOptionW")
)

type windowsProxySetter struct {
	mu      sync.Mutex
	applied bool
	saved   ProxyState // Apply 之前保存的原值
}

func platformProxySetter() ProxySetter { return &windowsProxySetter{} }

func (w *windowsProxySetter) Supported() bool { return true }

// Apply 保存原值后把系统代理指向 addr。
// 写一半失败时回滚已写的那项，不留「开关开着、地址是旧的」半截状态。
func (w *windowsProxySetter) Apply(addr string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	key, err := openInternetSettings()
	if err != nil {
		return err
	}
	defer closeKey(key)

	if !w.applied {
		// 只在首次 Apply 时保存原值，避免把我们自己的值当原值存下来；
		// 若当前已是上次异常退出的残留（正指向 addr），原值按「无代理」算，
		// 断开时不恢复到死地址（数据目录备份那边同理，见 normalizeOriginal）。
		w.saved = normalizeOriginal(readProxyState(key), addr)
	}
	if err := setDWORD(key, "ProxyEnable", 1); err != nil {
		return err
	}
	// 面板在本机 127.0.0.1，必须绕过代理直连，否则连接后大圆圈点不动。
	if err := setString(key, "ProxyOverride", bypassOverride(w.saved.Override)); err != nil {
		_ = writeEnable(key, w.saved)
		notifyProxyChanged()
		return err
	}
	if err := setString(key, "ProxyServer", addr); err != nil {
		// 回滚开关到原值，尽量不留半截状态；回滚也失败就如实带上。
		if rbErr := writeEnable(key, w.saved); rbErr != nil {
			return fmt.Errorf("%v（回滚系统代理开关也失败：%v，请手动检查系统代理设置）", err, rbErr)
		}
		notifyProxyChanged()
		return err
	}
	w.applied = true
	notifyProxyChanged()
	return nil
}

// Restore 恢复 Apply 前的原值（原值不存在则删掉我们写的值）。
// 恢复失败时保留 applied 状态，允许再次调用重试（面板退出/断开会再试，
// 数据目录备份也还在，下次启动还会自动恢复）。
func (w *windowsProxySetter) Restore() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.applied {
		return nil
	}
	key, err := openInternetSettings()
	if err != nil {
		return err
	}
	defer closeKey(key)

	if err := writeProxyState(key, w.saved); err != nil {
		notifyProxyChanged()
		return err
	}
	w.applied = false
	notifyProxyChanged()
	return nil
}

// CurrentProxy 读当前系统代理快照（启动残留检查用）。
func (w *windowsProxySetter) CurrentProxy() (ProxyState, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key, err := openInternetSettings()
	if err != nil {
		return ProxyState{}, err
	}
	defer closeKey(key)
	return readProxyState(key), nil
}

// SetProxyState 按快照整体写回系统代理（残留恢复用），并通知刷新。
func (w *windowsProxySetter) SetProxyState(st ProxyState) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	key, err := openInternetSettings()
	if err != nil {
		return err
	}
	defer closeKey(key)
	if err := writeProxyState(key, st); err != nil {
		notifyProxyChanged()
		return err
	}
	notifyProxyChanged()
	return nil
}

func readProxyState(key uintptr) ProxyState {
	enable, enableExists := queryDWORD(key, "ProxyEnable")
	server, serverExists := queryString(key, "ProxyServer")
	override, overrideExists := queryString(key, "ProxyOverride")
	return ProxyState{
		EnableExists:   enableExists,
		Enabled:        enableExists && enable != 0,
		ServerExists:   serverExists,
		Server:         server,
		OverrideExists: overrideExists,
		Override:       override,
	}
}

// writeProxyState 把快照写回：存在的项写值，不存在的项删掉。
// 两项都尝试，返回第一个错误。
func writeProxyState(key uintptr, st ProxyState) error {
	firstErr := writeEnable(key, st)
	var err error
	if st.ServerExists {
		err = setString(key, "ProxyServer", st.Server)
	} else {
		err = deleteValue(key, "ProxyServer")
	}
	if firstErr == nil {
		firstErr = err
	}
	if st.OverrideExists {
		err = setString(key, "ProxyOverride", st.Override)
	} else {
		err = deleteValue(key, "ProxyOverride")
	}
	if firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func writeEnable(key uintptr, st ProxyState) error {
	if !st.EnableExists {
		return deleteValue(key, "ProxyEnable")
	}
	var v uint32
	if st.Enabled {
		v = 1
	}
	return setDWORD(key, "ProxyEnable", v)
}

func notifyProxyChanged() {
	// 异步通知：InternetSetOption 的 REFRESH 在个别机器上会久等，
	// 不能拖住连接/断开（2026-12-18 真机大圆圈关不掉后加固）。
	go func() {
		// INTERNET_OPTION_SETTINGS_CHANGED=39, INTERNET_OPTION_REFRESH=37
		_, _, _ = procInternetSetOption.Call(0, 39, 0, 0)
		_, _, _ = procInternetSetOption.Call(0, 37, 0, 0)
	}()
}

func openInternetSettings() (uintptr, error) {
	return openRegKey(internetSettingsKey)
}

// openRegKey 打开 HKCU 下的子键（读写），系统代理与开机自启共用。
func openRegKey(path string) (uintptr, error) {
	subKey, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var key uintptr
	r, _, _ := procRegOpenKeyEx.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(subKey)),
		0,
		uintptr(keyRead|keyWrite),
		uintptr(unsafe.Pointer(&key)),
	)
	if r != errorSuccess {
		return 0, fmt.Errorf("打开注册表 %s 失败（错误码 %d）", path, r)
	}
	return key, nil
}

func closeKey(key uintptr) {
	_, _, _ = procRegCloseKey.Call(key)
}

func queryDWORD(key uintptr, name string) (uint32, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var valueType uint32
	var value uint32
	size := uint32(4)
	r, _, _ := procRegQueryValue.Call(
		key,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&valueType)),
		uintptr(unsafe.Pointer(&value)),
		uintptr(unsafe.Pointer(&size)),
	)
	if r != errorSuccess || valueType != regDWORD {
		return 0, false
	}
	return value, true
}

func queryString(key uintptr, name string) (string, bool) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var valueType uint32
	var size uint32
	r, _, _ := procRegQueryValue.Call(
		key,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&valueType)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if r != errorSuccess || size == 0 {
		return "", false
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegQueryValue.Call(
		key,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&valueType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if r != errorSuccess {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

func setDWORD(key uintptr, name string, value uint32) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r, _, _ := procRegSetValue.Call(
		key,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(regDWORD),
		uintptr(unsafe.Pointer(&value)),
		4,
	)
	if r != errorSuccess {
		return fmt.Errorf("写系统代理 %s 失败（错误码 %d）", name, r)
	}
	return nil
}

func setString(key uintptr, name, value string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	valuePtr, err := syscall.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	// 字节数含结尾 NUL，按 UTF-16 实际长度算。
	size := uint32(len(syscall.StringToUTF16(value)) * 2)
	r, _, _ := procRegSetValue.Call(
		key,
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(regSZ),
		uintptr(unsafe.Pointer(valuePtr)),
		uintptr(size),
	)
	if r != errorSuccess {
		return fmt.Errorf("写系统代理 %s 失败（错误码 %d）", name, r)
	}
	return nil
}

func deleteValue(key uintptr, name string) error {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	r, _, _ := procRegDeleteValue.Call(key, uintptr(unsafe.Pointer(namePtr)))
	if r != errorSuccess && r != errorFileNotFound {
		return fmt.Errorf("删系统代理 %s 失败（错误码 %d）", name, r)
	}
	return nil
}
