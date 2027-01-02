package model

import "time"

type LogEntry struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Source    string    `json:"source"`
	Message   string    `json:"message"`
	RequestID string    `json:"requestId,omitempty"`
}

type LogSettings struct {
	Level         string    `json:"level"`
	Persistent    bool      `json:"persistent"`
	RetentionDays int       `json:"retentionDays"`
	MaxRows       int       `json:"maxRows"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type LogFilter struct {
	ServerID  string
	AdapterID string
	Level     string
	// Levels 支持一次筛选多个级别（OR）；Level 保留单值兼容。
	Levels    []string
	Component string
	RequestID string
	Query     string
	From      *time.Time
	To        *time.Time
	Limit     int
	Offset    int
}
