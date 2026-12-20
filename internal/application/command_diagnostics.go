package application

import (
	"context"
	"easybot/internal/adapter/types"
	"encoding/json"
	"sort"
)

// PR #10 preview data is preserved but never implicitly converted or executed.
func IsPreviewCommandConfig(raw string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return false
	}
	_, ok := fields["schemaVersion"]
	return ok
}
func ValidateSimulationEvent(e types.Event) error {
	if len(e.Content) > 8192 || len(e.SenderName) > 512 || len(e.SenderID) > 128 || len(e.PeerID) > 128 || len(e.AdapterID) > 128 || len(e.Platform) > 128 || len(e.SenderRole) > 128 {
		return &ValidationError{Message: "模拟消息或身份超过长度上限"}
	}
	return nil
}
func (s *Records) ValidateCommand(ctx context.Context, detail string) error {
	return s.ValidateServerCommand(ctx, "", detail)
}

func (s *Records) ValidateServerCommand(ctx context.Context, serverID, detail string) error {
	item := Record{Kind: "commands", ServerID: serverID, Detail: detail}
	if err := s.validateServerReference(ctx, item); err != nil {
		return err
	}
	command, err := ParseCommandDefinition(detail)
	if err != nil {
		return err
	}
	return s.ValidateCommandReferences(ctx, serverID, command)
}
func (s *Commands) SimulateDraft(ctx context.Context, item Record, e types.Event) (CommandDecision, error) {
	return s.SimulateDraftForServer(ctx, "", item, e)
}

func (s *Commands) SimulateDraftForServer(ctx context.Context, serverID string, item Record, e types.Event) (CommandDecision, error) {
	if err := ValidateSimulationEvent(e); err != nil {
		return CommandDecision{}, err
	}
	item.Kind = "commands"
	item.ServerID = serverID
	if err := NewRecords(s.repository).ValidateServerCommand(ctx, serverID, item.Detail); err != nil {
		return CommandDecision{}, err
	}
	e, err := s.scopeEvent(ctx, serverID, e)
	if err != nil {
		return CommandDecision{}, err
	}
	if item.ServerID != e.ServerID {
		return CommandDecision{}, &ValidationError{Message: "命令草稿不属于当前服务器"}
	}
	d, _ := s.inspect(ctx, item, e)
	return d, nil
}

type CommandEvaluation struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Result *CommandDecision `json:"result,omitempty"`
	Error  string           `json:"error,omitempty"`
}
type CommandDiagnostics struct {
	ServerID     string              `json:"serverId,omitempty"`
	Simulated    bool                `json:"simulated"`
	Executed     bool                `json:"executed"`
	Items        []CommandEvaluation `json:"items"`
	Matched      int                 `json:"matched"`
	Allowed      int                 `json:"allowed"`
	Invalid      int                 `json:"invalid"`
	Disabled     int                 `json:"disabled"`
	Unsupported  int                 `json:"unsupported"`
	Conflict     bool                `json:"conflict"`
	FirstMatchID string              `json:"firstMatchId,omitempty"`
}

// Use Handle's evaluator and stable ID order, including denied first matches.
// No send, audit reservation or cooldown consumption occurs.
func (s *Commands) Diagnose(ctx context.Context, e types.Event) (CommandDiagnostics, error) {
	return s.DiagnoseForServer(ctx, "", e)
}

func (s *Commands) DiagnoseForServer(ctx context.Context, serverID string, e types.Event) (CommandDiagnostics, error) {
	report := CommandDiagnostics{Simulated: true, Items: []CommandEvaluation{}}
	if err := ValidateSimulationEvent(e); err != nil {
		return report, err
	}
	items, scopedEvent, err := s.candidatesForServer(ctx, serverID, e)
	if err != nil {
		return report, err
	}
	e = scopedEvent
	return s.diagnoseItems(ctx, items, e)
}

func (s *Commands) diagnoseItems(ctx context.Context, items []Record, e types.Event) (CommandDiagnostics, error) {
	report := CommandDiagnostics{ServerID: e.ServerID, Simulated: true, Items: []CommandEvaluation{}}
	if len(items) > 500 {
		return report, &ValidationError{Message: "诊断最多支持 500 条命令，请先精简配置"}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if IsPreviewCommandConfig(item.Detail) {
			report.Unsupported++
			continue
		}
		if !item.Enabled {
			report.Disabled++
			continue
		}
		entry := CommandEvaluation{ID: item.ID, Name: item.Name}
		if err := ValidateCommandRecord(item); err != nil {
			entry.Error = err.Error()
			report.Invalid++
		} else {
			d, _ := s.inspect(ctx, item, e)
			entry.Result = &d
			if d.Matched {
				report.Matched++
				if report.FirstMatchID == "" {
					report.FirstMatchID = item.ID
				}
			}
			if d.Allowed {
				report.Allowed++
			}
		}
		report.Items = append(report.Items, entry)
	}
	report.Conflict = report.Matched > 1
	return report, nil
}
