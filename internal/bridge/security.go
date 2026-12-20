package bridge

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"

	"easybot/internal/model"
)

// Identify carries only a token. Never pick a server by list order or by a
// client-provided ID, even when a duplicate record is currently disabled.
func (m *Manager) authenticateIdentify(token string) (model.Record, error) {
	if strings.TrimSpace(token) == "" {
		return model.Record{}, ErrUnknownServer
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	servers, err := m.db.List(ctx, "servers")
	if err != nil {
		return model.Record{}, err
	}
	var match model.Record
	for _, server := range servers {
		if tokensEqual(ServerToken(server), token) {
			if match.ID != "" {
				return model.Record{}, ErrUnknownServer
			}
			match = server
		}
	}
	if match.ID == "" || !match.Enabled {
		return model.Record{}, ErrUnknownServer
	}
	return match, nil
}

func tokensEqual(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
