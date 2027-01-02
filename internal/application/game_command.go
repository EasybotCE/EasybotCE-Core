package application

import (
	"context"
	"easybot/internal/adapter/types"
	"easybot/internal/bridge"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type GameExecutor interface {
	Execute(context.Context, string, string, string) (string, string)
}

func (s *Commands) SetGameExecutor(g GameExecutor, notify func(string, string, string)) {
	s.game = g
	s.notify = notify
}

var (
	gameVerb    = regexp.MustCompile("^[a-zA-Z0-9_:.-]+$")
	gameArg     = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	placeholder = regexp.MustCompile("^\\{arg([1-9]|[12][0-9]|3[0-2])\\}$")
)

func validGame(a *CommandAction) bool {
	if a.Executor != "player" && a.Executor != "console" || len(a.Command) > 1024 || strings.ContainsAny(a.Command, "\r\n;\x00|&\u2028\u2029") {
		return false
	}
	parts := strings.Fields(a.Command)
	if len(parts) == 0 || !gameVerb.MatchString(parts[0]) {
		return false
	}
	for _, p := range parts[1:] {
		if strings.ContainsAny(p, "{}") && !placeholder.MatchString(p) {
			return false
		}
	}
	return true
}
func gameLine(template string, args []string) (string, bool) {
	for _, v := range args {
		if !gameArg.MatchString(v) {
			return "", false
		}
	}
	parts := strings.Fields(template)
	for i, v := range parts {
		if match := placeholder.FindStringSubmatch(v); match != nil {
			n, _ := strconv.Atoi(match[1])
			if n > len(args) {
				return "", false
			}
			parts[i] = args[n-1]
		}
	}
	line := strings.Join(parts, " ")
	return line, len(line) <= 1024
}

type ServerGame struct {
	DB     CommandRepository
	Bridge *bridge.Manager
	Local  interface{ Command(string, string) error }
}

func (g ServerGame) Execute(ctx context.Context, sid, player, line string) (string, string) {
	row, err := g.DB.Get(ctx, "servers", sid)
	var meta struct{ Mode string }
	if err != nil || !row.Enabled || json.Unmarshal([]byte(row.Detail), &meta) != nil {
		return "failed", "game_unavailable"
	}
	if player == "" && meta.Mode == "managed" {
		if g.Local == nil || g.Local.Command(sid, line) != nil {
			return "failed", "game_unavailable"
		}
		return "accepted", "game_submitted"
	}
	if g.Bridge == nil || !g.Bridge.Online(sid) {
		return "failed", "game_offline"
	}
	var raw []byte
	if player != "" {
		raw, err = g.Bridge.RunBoundCommand(ctx, sid, player, line)
		if err == bridge.ErrPlayerUnsupported {
			return "failed", "player_unsupported"
		}
		if err == bridge.ErrPlayerOffline {
			return "failed", "player_offline"
		}
	} else {
		raw, err = g.Bridge.RunCommand(ctx, sid, "", line)
	}
	var out struct {
		Success *bool
		Error   bool
		Result  string
		Exec    string `json:"exec_op"`
	}
	want := bridge.ExecRunCommand
	if player != "" {
		want = "RUN_PLAYER_COMMAND"
	}
	if err != nil || json.Unmarshal(raw, &out) != nil || out.Exec != want {
		return "failed", "game_unknown"
	}
	if out.Error || out.Success != nil && !*out.Success || strings.HasPrefix(out.Result, "无法执行命令") {
		return "failed", "game_rejected"
	}
	if out.Result != "" {
		return "accepted", "game_result"
	}
	if out.Success == nil {
		return "failed", "game_unknown"
	}
	return "accepted", "game_accepted"
}
func (s *Commands) executeGame(ctx context.Context, e types.Event, d CommandDecision) (string, string) {
	if s.game == nil {
		return "failed", "game_unavailable"
	}
	run, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	state, reason := s.game.Execute(run, e.ServerID, d.papiPlayer, d.Reply)
	msg := map[string]string{"game_submitted": "已发送到本服控制台", "game_accepted": "本服插件已接受指令", "game_result": "本服插件已返回结果", "player_unsupported": "本服插件不支持以玩家身份执行", "player_offline": "绑定玩家未在线", "game_unknown": "指令结果未确认，请勿重复执行"}[reason]
	if msg == "" {
		msg = "指令未能执行"
	}
	if s.sender != nil && s.sendReply(ctx, e, msg) != nil {
		s.logger.Warn("游戏指令回执投递失败", "server", e.ServerID, "reason", reason)
	}
	return state, reason
}
