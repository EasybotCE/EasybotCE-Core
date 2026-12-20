package main

import (
	"os"

	"easybot/internal/bootstrap"
	"easybot/internal/platform"
)

func main() {
	// 控制台窗口与任务栏使用 exe 内嵌图标；失败不影响服务。
	platform.SetConsoleWindowIcon()
	if code := bootstrap.Run(); code != 0 {
		bootstrap.WaitAfterFailure()
		os.Exit(code)
	}
}