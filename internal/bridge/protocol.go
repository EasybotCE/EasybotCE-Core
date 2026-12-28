// Package bridge implements the EasyBot Java Bridge 1.7.x JSON WebSocket protocol.
package bridge

import (
	adaptertypes "easybot/internal/adapter/types"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
)

// OpCode values match the numeric Java OpCodeAdapter wire format.
type OpCode int

const (
	OpHello           OpCode = iota // server -> client, first message on connect
	OpIdentify                      // client -> server, carries the server token
	OpHeartBeat                     // client -> server, periodic keep-alive
	OpIdentifySuccess               // server -> client, authentication accepted
	OpPacket                        // both ways, carries exec_op + callback_id
	OpCallBack                      // both ways, answer to a previous callback_id
)

// maxFrameSize bounds a single WebSocket message. The original plugins only
// send small JSON documents; chat lines are clipped well below this.
const maxFrameSize = 1 << 20

// ProtocolVersion identifies the original flat protocol in the Core status API
// only. The Java client does not negotiate or transmit a protocol version.
const ProtocolVersion = 1

// HelloPacket.Token is a random per-connection value, never a server credential.
type HelloPacket struct {
	Op        OpCode `json:"op"`
	Version   string `json:"version"`
	System    string `json:"system"`
	Dotnet    string `json:"dotnet"`
	SessionID string `json:"session_id"`
	Token     string `json:"token"`
	Interval  int    `json:"interval"`
}

// IdentifyPacket is the plugin's answer to HelloPacket. Token is the long-lived
// per-server token configured inside the Minecraft plugin.
type IdentifyPacket struct {
	Token             string `json:"token"`
	Op                OpCode `json:"op"`
	PluginVersion     string `json:"plugin_version"`
	ServerDescription string `json:"server_description"`
}

// IdentifySuccessPacket confirms authentication and tells the plugin which
// server record it was matched to.
type IdentifySuccessPacket struct {
	Op                   OpCode `json:"op"`
	ServerName           string `json:"server_name"`
	SupportGetPluginList bool   `json:"support_get_plugin_list"`
}

// HeartbeatPacket is a bare keep-alive marker.
type HeartbeatPacket struct {
	Op OpCode `json:"op"`
}

// PacketHeader is the minimal shape needed to route an op=OpPacket frame by its
// exec_op before decoding the full payload.
type PacketHeader struct {
	Op         OpCode `json:"op"`
	CallbackID string `json:"callback_id"`
	ExecOp     string `json:"exec_op"`
}

// PlayerInfo mirrors EasyBot.Bridge.Models.PlayerInfo. RawName keeps the
// display name with formatting codes intact.
type PlayerInfo struct {
	PlayerName    string `json:"player_name"`
	PlayerUUID    string `json:"player_uuid"`
	IP            string `json:"ip"`
	SkinURL       string `json:"skin_url"`
	Bedrock       bool   `json:"bedrock"`
	PlayerNameRaw string `json:"player_name_raw"`
}

// SyncMessagePacket is the chat event reported by the Minecraft plugin.
type SyncMessagePacket struct {
	Op         OpCode     `json:"op"`
	CallbackID string     `json:"callback_id"`
	ExecOp     string     `json:"exec_op"`
	Player     PlayerInfo `json:"player"`
	Message    string     `json:"message"`
	UseCommand bool       `json:"use_command"`
}

// SyncEnterExitMessagePacket reports a player joining or leaving.
type SyncEnterExitMessagePacket struct {
	Op         OpCode     `json:"op"`
	CallbackID string     `json:"callback_id"`
	ExecOp     string     `json:"exec_op"`
	Player     PlayerInfo `json:"player"`
	IsEnter    bool       `json:"is_enter"`
	Players    string     `json:"players,omitempty"`
}

// SyncDeathMessagePacket reports a death message.
type SyncDeathMessagePacket struct {
	Op         OpCode     `json:"op"`
	CallbackID string     `json:"callback_id"`
	ExecOp     string     `json:"exec_op"`
	Player     PlayerInfo `json:"player"`
	Raw        string     `json:"raw"`
	Killer     string     `json:"killer"`
}

// ServerStatePacket reports the online player list. Players is a
// comma-separated string, matching the original packet.
type ServerStatePacket struct {
	Op      OpCode `json:"op"`
	Token   string `json:"token"`
	Players string `json:"players"`
}

// OutPacket is a host-initiated op=OpPacket frame with arbitrary payload.
type OutPacket struct {
	Op         OpCode `json:"op"`
	CallbackID string `json:"callback_id"`
	ExecOp     string `json:"exec_op"`
}

// SendToChatPacket makes the Minecraft plugin broadcast a line to every player.
type SendToChatPacket struct {
	Op         OpCode `json:"op"`
	CallbackID string `json:"callback_id"`
	ExecOp     string `json:"exec_op"`
	Text       string `json:"text"`
	Extra      []any  `json:"extra,omitempty"`
}

func bridgeSegments(segments []adaptertypes.Segment) []any {
	types := map[string]int{"text": 2, "image": 3, "at": 4, "file": 5, "reply": 6, "face": 7}
	out := make([]any, 0, len(segments))
	for _, segment := range segments {
		typ, ok := types[segment.Type]
		if !ok {
			continue
		}
		item := map[string]any{"type": typ}
		for key, value := range segment.Data {
			if segment.Type == "text" && key == "text" {
				value = clampChatLine(value)
			}
			item[key] = value
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// RunCommandPacket asks the plugin to execute a command as a player or from the
// console when PlayerName is empty.
type RunCommandPacket struct {
	Op         OpCode `json:"op"`
	CallbackID string `json:"callback_id"`
	ExecOp     string `json:"exec_op"`
	PlayerName string `json:"player_name"`
	Command    string `json:"command"`
	EnablePapi bool   `json:"enable_papi"`
}

// exec_op values used by the Minecraft-to-host direction.
const (
	ExecSyncMessage          = "SYNC_MESSAGE"
	ExecSyncEnterExitMessage = "SYNC_ENTER_EXIT_MESSAGE"
	ExecSyncDeathMessage     = "SYNC_DEATH_MESSAGE"
	ExecPlayerJoin           = "PLAYER_JOIN"
	ExecNeedSyncSetting      = "NEED_SYNC_SETTING"
	ExecGetBindInfo          = "GET_BIND_INFO"
	ExecQueryBindStatus      = "QUERY_BIND_STATUS"
	ExecStartBind            = "START_BIND"
	ExecGetSocialAccount     = "GET_SOCIAL_ACCOUNT"
	ExecReportPlayer         = "REPORT_PLAYER"
	ExecServerStateChanged   = "SERVER_STATE_CHANGED"
)

// exec_op values used by the host-to-Minecraft direction.
const (
	ExecSyncSettingsUpdated = "SYNC_SETTINGS_UPDATED"
	ExecSendToChat          = "SEND_TO_CHAT"
	ExecRunCommand          = "RUN_COMMAND"
	ExecPlaceholderQuery    = "PLACEHOLDER_API_QUERY"
	ExecGetServerInfo       = "GET_SERVER_INFO"
)

// Reject versioned envelopes even if they also repeat an operation at the top level.
func decodeHeader(raw []byte) (PacketHeader, error) {
	var frame struct {
		PacketHeader
		Version json.RawMessage `json:"protocol_version"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		return PacketHeader{}, err
	}
	if frame.Version != nil || frame.Payload != nil || frame.Op < OpIdentify || frame.Op > OpCallBack ||
		(frame.Op == OpPacket && frame.ExecOp == "") {
		return PacketHeader{}, errors.New("invalid Bridge packet")
	}
	return frame.PacketHeader, nil
}

// clampChatLine trims control characters that would let a remote chat line
// forge a second line in the Minecraft console or the social platform.
func clampChatLine(value string) string {
	var out strings.Builder
	for _, r := range value {
		if r == '\r' || r == '\n' || r == '\t' || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		if unicode.IsControl(r) || r == '\u200b' || r == '\ufeff' ||
			r == '\u061c' || r == '\u200e' || r == '\u200f' ||
			(r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') {
			continue
		}
		if out.Len()+len(string(r)) > 2000 {
			break
		}
		out.WriteRune(r)
	}
	return out.String()
}
