//go:build windows

package platform

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procGetConsoleWindow = kernel32.NewProc("GetConsoleWindow")
	procSendMessageW     = user32.NewProc("SendMessageW")
	procExtractIconExW   = shell32.NewProc("ExtractIconExW")
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// SetConsoleWindowIcon 让控制台窗口和任务栏使用可执行文件内嵌的图标。
// 图标仅影响外观；任何一步失败都静默返回，不影响服务启动。
func SetConsoleWindowIcon() {
	window, _, _ := procGetConsoleWindow.Call()
	if window == 0 {
		return
	}
	executable, err := os.Executable()
	if err != nil {
		return
	}
	path, err := syscall.UTF16PtrFromString(executable)
	if err != nil {
		return
	}
	var large, small uintptr
	count, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(path)), 0,
		uintptr(unsafe.Pointer(&large)), uintptr(unsafe.Pointer(&small)), 1)
	if count == 0 {
		return
	}
	if small != 0 {
		_, _, _ = procSendMessageW.Call(window, wmSetIcon, iconSmall, small)
	}
	if large != 0 {
		_, _, _ = procSendMessageW.Call(window, wmSetIcon, iconBig, large)
	}
}