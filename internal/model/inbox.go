package model

import "easybot/internal/adapter/types"
import "time"

type InboxEvent struct {
	CreatedAt time.Time
	Key       string
	AdapterID string
	Event     types.Event
}
