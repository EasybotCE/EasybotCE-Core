package api

import (
	"bytes"
	"encoding/csv"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"easybot/internal/application"
	"easybot/internal/store"
)

const maxLogExportRows = 10000

// parseLogFilter 解析日志筛选参数。level 支持逗号分隔的多个级别（如 warn,error）；
// 旧的单个 level 写法保持兼容。from/to 使用 RFC3339 时间戳。
func parseLogFilter(r *http.Request) (store.LogFilter, error) {
	q := r.URL.Query()
	filter := store.LogFilter{
		ServerID:  q.Get("serverId"),
		AdapterID: q.Get("adapterId"),
		Component: q.Get("component"),
		RequestID: q.Get("requestId"),
		Query:     q.Get("q"),
	}
	if raw := strings.TrimSpace(q.Get("level")); raw != "" {
		seen := map[string]bool{}
		for _, part := range strings.Split(raw, ",") {
			level := strings.ToLower(strings.TrimSpace(part))
			if level == "" {
				continue
			}
			if level != "debug" && level != "info" && level != "warn" && level != "error" {
				return store.LogFilter{}, errors.New("level must be debug/info/warn/error")
			}
			if !seen[level] {
				seen[level] = true
				filter.Levels = append(filter.Levels, level)
			}
		}
	}
	if raw := q.Get("from"); raw != "" {
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return store.LogFilter{}, errors.New("from must be an RFC3339 timestamp")
		}
		filter.From = &value
	}
	if raw := q.Get("to"); raw != "" {
		value, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return store.LogFilter{}, errors.New("to must be an RFC3339 timestamp")
		}
		filter.To = &value
	}
	return filter, nil
}

func (s *server) recentLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset := 0
	var err error
	if raw := r.URL.Query().Get("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "offset must be a non-negative integer"})
		return
	}
	filter, err := parseLogFilter(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	filter.Limit, filter.Offset = limit, offset
	page, err := s.logService.List(r.Context(), filter)
	if err != nil {
		if errors.Is(err, application.ErrLogLimit) || errors.Is(err, application.ErrLogOffset) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		} else {
			http.Error(w, "log query failed", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// exportLogs 以 CSV 导出当前筛选结果，最多 maxLogExportRows 条。导出包含持久化
// 日志与尚未落库的内存缓冲条目，按时间倒序排列。
func (s *server) exportLogs(w http.ResponseWriter, r *http.Request) {
	filter, err := parseLogFilter(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
		return
	}
	items, err := s.logService.Export(r.Context(), filter, maxLogExportRows)
	if err != nil {
		http.Error(w, "log export failed", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	writer := csv.NewWriter(&buf)
	_ = writer.Write([]string{"time", "level", "source", "requestId", "message"})
	for _, item := range items {
		_ = writer.Write([]string{item.Time.UTC().Format(time.RFC3339Nano), item.Level, item.Source, item.RequestID, item.Message})
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		http.Error(w, "log export failed", http.StatusInternalServerError)
		return
	}
	filename := "easybot-logs-" + time.Now().UTC().Format("20060102-150405") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if len(items) >= maxLogExportRows {
		w.Header().Set("X-Easybot-Truncated", "true")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func (s *server) logStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.logService.Status(r.Context())
	if err != nil {
		http.Error(w, "log settings unavailable", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *server) updateLogSettings(w http.ResponseWriter, r *http.Request) {
	var settings store.LogSettings
	if !decode(w, r, &settings) {
		return
	}
	updated, err := s.logService.UpdateSettings(r.Context(), settings)
	if err != nil {
		switch {
		case errors.Is(err, application.ErrLogSettingsInvalid):
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": application.ErrLogSettingsInvalid.Error()})
		case errors.Is(err, application.ErrLogSettingsUnavailable):
			http.Error(w, "log settings unavailable", http.StatusInternalServerError)
		default:
			http.Error(w, "log settings update failed", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func levelFor(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "error":
		return slog.LevelError
	case "warn":
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}
