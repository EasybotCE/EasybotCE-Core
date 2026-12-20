//go:build !windows

package platform

// SetConsoleWindowIcon 仅在 Windows 上有实现；其他平台无需处理窗口图标。
func SetConsoleWindowIcon() {}