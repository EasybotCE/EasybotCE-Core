package application

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"easybot/internal/adapter/types"
	"easybot/internal/bridge"
)

type PlaceholderResolver interface {
	QueryPlaceholders(ctx context.Context, serverID, player, query string) (string, error)
}

func (s *Commands) SetPlaceholderResolver(resolver PlaceholderResolver) {
	s.placeholders = resolver
}

type commandPlayerStore interface {
	BoundPlayerName(context.Context, string, string, string) (string, bool, error)
}

var papiPattern = regexp.MustCompile(`%[a-zA-Z0-9]+_[^%{}\s]{1,256}%`)

func papiTokens(template string) []string {
	seen := make(map[string]bool)
	var tokens []string
	for _, token := range papiPattern.FindAllString(template, -1) {
		if !seen[token] {
			seen[token] = true
			tokens = append(tokens, token)
		}
	}
	return tokens
}

// Core and PAPI replacements happen in one pass. Neither message data nor the
// result of an expansion can introduce a new placeholder to be evaluated.
func commandReply(template string, e types.Event, args, replacements []string) string {
	replacements = append(replacements, "{sender}", e.SenderName, "{senderId}", e.SenderID, "{peerId}", e.PeerID, "{args}", strings.Join(args, " "))
	for i, arg := range args {
		replacements = append(replacements, fmt.Sprintf("{arg%d}", i+1), arg)
	}
	return strings.NewReplacer(replacements...).Replace(template)
}

func needsPAPIPlayer(c TextCommand) bool {
	if c.Action == nil || c.Action.Type != "papi" {
		return false
	}
	switch c.Action.PAPIPlayer {
	case "bound":
		return true
	case "server":
		return false
	}
	for _, token := range papiTokens(c.Reply) {
		if strings.HasPrefix(strings.ToLower(token), "%player_") {
			return true
		}
	}
	return false
}

func (s *Commands) papiPlayer(ctx context.Context, e types.Event) (string, string) {
	repo, ok := s.repository.(commandPlayerStore)
	if !ok || e.Platform == "" {
		return "", "binding_check_unavailable"
	}
	name, bound, err := repo.BoundPlayerName(ctx, e.ServerID, e.Platform, e.SenderID)
	if err != nil {
		return "", "binding_check_failed"
	}
	if !bound {
		return "", "binding_required"
	}
	if name == "" {
		return "", "papi_player_unknown"
	}
	return name, ""
}

func (s *Commands) resolvePAPI(ctx context.Context, e types.Event, c TextCommand, d CommandDecision) (string, string) {
	if s.placeholders == nil {
		return "", "papi_unavailable"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tokens := papiTokens(c.Reply)
	// Query only administrator-defined tokens, once per message. Do not send
	// user inputs, sender names or the rest of the template to the plugin.
	raw, err := s.placeholders.QueryPlaceholders(ctx, e.ServerID, d.papiPlayer, strings.Join(tokens, "\n"))
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "", "papi_timeout"
	case errors.Is(err, bridge.ErrServerOffline):
		return "", "papi_offline"
	case err != nil:
		return "", "papi_query_failed"
	}
	if len(raw) > 4000 {
		return "", "reply_too_long"
	}
	values := strings.Split(raw, "\n")
	if len(values) != len(tokens) {
		return "", "papi_invalid_result"
	}
	var pairs []string
	for i, token := range tokens {
		if values[i] == token {
			return "", "papi_unresolved"
		}
		pairs = append(pairs, token, values[i])
	}
	reply := commandReply(c.Reply, e, d.Args, pairs)
	if len(reply) > 4000 {
		return "", "reply_too_long"
	}
	if strings.TrimSpace(reply) == "" {
		return "", "papi_invalid_result"
	}
	return reply, ""
}
