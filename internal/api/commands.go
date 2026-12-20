package api

import "net/http"

func (s *server) simulateCommand(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "命令模拟必须从服务器详情进入"})
}

func (s *server) commandAudit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"message": "命令审计必须从服务器详情进入"})
}
