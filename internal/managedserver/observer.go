package managedserver

import "time"

// ProcessEvent 描述托管服务器本机进程的一次生命周期变化。State 取值为
// started、stopped 或 failed；failed 时 Error 包含进程退出错误。
type ProcessEvent struct {
	ServerID string    `json:"serverId"`
	State    string    `json:"state"`
	PID      int       `json:"pid,omitempty"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"at"`
}

// ProcessObserver 接收托管进程事件。回调在独立 goroutine 中触发，不应阻塞
// 进程管理；实现方负责自身线程安全。
type ProcessObserver func(ProcessEvent)

// SetProcessObserver 设置进程生命周期观察者；通常在启动所有托管进程前调用一次。
func (m *Manager) SetProcessObserver(observer ProcessObserver) {
	m.mu.Lock()
	m.observer = observer
	m.mu.Unlock()
}
