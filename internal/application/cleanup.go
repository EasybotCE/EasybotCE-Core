package application

import (
	"context"
	"easybot/internal/model"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"slices"
	"strings"
	"sync"
	"time"
)

type RetainRule struct {
	Op       string       `json:"op"`
	Servers  []string     `json:"servers,omitempty"`
	N        int          `json:"n,omitempty"`
	Children []RetainRule `json:"children,omitempty"`
}
type CleanupPolicy struct {
	Version string     `json:"version"`
	Grace   int        `json:"graceHours"`
	Exempt  []string   `json:"exempt"`
	Rule    RetainRule `json:"rule"`
}

func (r RetainRule) Validate(ids map[string]bool, depth int) error {
	bad := errors.New("请检查保留条件、服务器选择或数量")
	if depth > 5 || len(r.Children)+len(r.Servers) == 0 || len(r.Children)+len(r.Servers) > 100 {
		return bad
	}
	if r.Op != "all" && r.Op != "any" && r.Op != "atLeast" {
		return bad
	}
	if r.Op == "atLeast" && (len(r.Children) > 0 || r.N < 1 || r.N > len(r.Servers)) {
		return bad
	}
	seen := map[string]bool{}
	for _, id := range r.Servers {
		if id == "" || seen[id] {
			return bad
		}
		seen[id] = true
		ids[id] = true
	}
	for _, child := range r.Children {
		if err := child.Validate(ids, depth+1); err != nil {
			return err
		}
	}
	return nil
}
func (r RetainRule) Match(bindings map[string]bool) (bool, string) {
	count := 0
	parts := []string{}
	for _, id := range r.Servers {
		if bindings[id] {
			count++
		}
	}
	for _, child := range r.Children {
		hit, explain := child.Match(bindings)
		if hit {
			count++
		}
		parts = append(parts, explain)
	}
	n := 1
	if r.Op == "all" {
		n = len(r.Servers) + len(r.Children)
	} else if r.Op == "atLeast" {
		n = r.N
	}
	return count >= n, fmt.Sprintf("%s %d/%d %s", r.Op, count, n, strings.Join(parts, " · "))
}

type Review struct {
	model.Member
	Bound     map[string]bool `json:"bound"`
	Reason    string          `json:"reason"`
	Match     string          `json:"match"`
	Candidate bool            `json:"candidate"`
}

func (p CleanupPolicy) Review(m model.Member, b map[string]bool, unknown, admin bool, now time.Time) Review {
	keep, why := p.Rule.Match(b)
	r := Review{Member: m, Bound: b, Match: why}
	switch {
	case m.Bot || m.Role == "admin" || m.Role == "owner":
		r.Reason = "protected"
	case slices.Contains(p.Exempt, m.ID):
		r.Reason = "exempt"
	case unknown || m.Role != "member" || strings.TrimSpace(m.Name) == "" || m.Joined <= 0:
		r.Reason = "unknown"
	case time.Unix(m.Joined, 0).Add(time.Duration(p.Grace) * time.Hour).After(now):
		r.Reason = "grace"
	case keep:
		r.Reason = "retained"
	case !admin:
		r.Reason = "permission"
	default:
		r.Candidate = true
		r.Reason = "candidate"
	}
	return r
}

type GroupRuntime interface {
	GroupMembers(context.Context, string, string) ([]model.Member, string, error)
	CheckMembers(context.Context, string, string, string) (model.MembershipCheck, error)
	RemoveMember(context.Context, string, string, string, string, string) error
}
type GroupStore interface {
	State(context.Context, string, string, string, any) error
	WriteState(context.Context, string, string, string, any, bool) error
	WorkspaceLog(context.Context, string, string, string, any) error
	Get(context.Context, string, string) (model.Record, error)
	ServerSocialGroup(context.Context, string, string, string, string) (model.ServerSocialGroup, error)
	CleanupBindings(context.Context, string, string) ([]model.Binding, error)
}
type ReviewBatch struct {
	Token                                              string   `json:"token"`
	Items                                              []Review `json:"items"`
	CanRemove                                          bool     `json:"canRemove"`
	version, adapter, group, self, platform, runtimeID string
	expires                                            time.Time
}
type Cleanup struct {
	DB      GroupStore
	Runtime GroupRuntime
	mu      sync.Mutex
	batches map[string]ReviewBatch
}

func (c *Cleanup) validate(ctx context.Context, a, g string, p CleanupPolicy) (map[string]bool, error) {
	ids := map[string]bool{}
	if err := p.Rule.Validate(ids, 1); err != nil {
		return nil, err
	}
	if p.Grace < 0 || p.Grace > 8760 {
		return nil, errors.New("宽限期必须在 0–8760 小时之间")
	}
	for sid := range ids {
		server, e := c.DB.Get(ctx, "servers", sid)
		if e != nil || !server.Enabled {
			return nil, errors.New("所选服务器不可用")
		}
		link, e := c.DB.ServerSocialGroup(ctx, sid, a, "group", g)
		if e != nil || !link.Enabled {
			return nil, errors.New("请先启用所选服务器的群聊关联")
		}
	}
	return ids, nil
}
func (c *Cleanup) Save(ctx context.Context, a, g string, p CleanupPolicy) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, v := range p.Exempt {
		p.Exempt[i] = strings.TrimSpace(v)
		if p.Exempt[i] == "" {
			return errors.New("豁免账号不能为空")
		}
	}
	if _, e := c.validate(ctx, a, g, p); e != nil {
		return e
	}
	var old CleanupPolicy
	if e := c.DB.State(ctx, "cleanup", a, g, &old); e != nil {
		return e
	}
	if old.Version != p.Version {
		return errors.New("策略已变化，请刷新")
	}
	p.Version = uuid.NewString()
	return c.DB.WriteState(ctx, "cleanup", a, g, p, true)
}
func (c *Cleanup) scan(ctx context.Context, a, g, target string) (ReviewBatch, error) {
	batch := ReviewBatch{adapter: a, group: g}
	var p CleanupPolicy
	if e := c.DB.State(ctx, "cleanup", a, g, &p); e != nil {
		return batch, e
	}
	ids, e := c.validate(ctx, a, g, p)
	if e != nil {
		return batch, e
	}
	check, e := c.Runtime.CheckMembers(ctx, a, g, target)
	if e != nil {
		return batch, e
	}
	// The platform call may block while the operator edits policy or links.
	var current CleanupPolicy
	if e = c.DB.State(ctx, "cleanup", a, g, &current); e != nil || current.Version != p.Version {
		return batch, errors.New("策略已变化，请重新预览")
	}
	if _, e = c.validate(ctx, a, g, current); e != nil {
		return batch, e
	}
	if check.Platform != "qq" && check.Platform != "qqbot" || check.Self == "" {
		return batch, errors.New("无法确认机器人身份")
	}
	batch.runtimeID = check.RuntimeID
	batch.self, batch.platform, batch.version, batch.CanRemove = check.Self, check.Platform, p.Version, check.CanRemove
	bound := map[string]map[string]bool{}
	unknown := map[string]bool{}
	for sid := range ids {
		rows, e := c.DB.CleanupBindings(ctx, sid, target)
		if e != nil {
			return batch, e
		}
		for _, b := range rows {
			platform := model.Platform(b.PlatformType)
			if platform == "qq" && strings.ContainsAny(b.AccountID, "eE") && strings.Contains(b.AccountID, "+") {
				return batch, errors.New("存在无法核实的历史账号 ID，请先确认绑定记录")
			}
			if platform != check.Platform {
				if platform != "qq" && platform != "qqbot" {
					unknown[b.AccountID] = true
				}
				continue
			}
			if bound[b.AccountID] == nil {
				bound[b.AccountID] = map[string]bool{}
			}
			bound[b.AccountID][sid] = true
		}
	}
	for _, m := range check.Members {
		if m.ID == check.Self {
			m.Bot = true
		}
		b := bound[m.ID]
		if b == nil {
			b = map[string]bool{}
		}
		for sid := range ids {
			if _, ok := b[sid]; !ok {
				b[sid] = false
			}
		}
		batch.Items = append(batch.Items, p.Review(m, b, unknown[m.ID], batch.CanRemove, time.Now()))
	}
	return batch, nil
}
func (c *Cleanup) Preview(ctx context.Context, a, g string) (ReviewBatch, error) {
	b, e := c.scan(ctx, a, g, "")
	if e != nil {
		return b, e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.batches == nil {
		c.batches = map[string]ReviewBatch{}
	}
	for token, old := range c.batches {
		if time.Now().After(old.expires) || old.adapter == a && old.group == g {
			delete(c.batches, token)
		}
	}
	b.Token = uuid.NewString()
	b.expires = time.Now().Add(5 * time.Minute)
	c.batches[b.Token] = b
	return b, nil
}

type Receipt struct {
	ID      string `json:"id"`
	Result  string `json:"result"`
	Message string `json:"message"`
}

func (c *Cleanup) Execute(ctx context.Context, a, g, token string, ids []string) ([]Receipt, error) {
	c.mu.Lock()
	b, ok := c.batches[token]
	delete(c.batches, token)
	c.mu.Unlock()
	if !ok || b.adapter != a || b.group != g || !time.Now().Before(b.expires) || len(ids) == 0 {
		return nil, errors.New("请重新预览")
	}
	selected := map[string]int64{}
	for _, m := range b.Items {
		if m.Candidate {
			selected[m.ID] = m.Joined
		}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if selected[id] == 0 || seen[id] {
			return nil, errors.New("选择包含无效成员")
		}
		seen[id] = true
	}
	results := []Receipt{}
	for _, id := range ids {
		result := Receipt{ID: id, Result: "skipped", Message: "changed"}
		now, e := c.scan(ctx, a, g, id)
		if e != nil {
			result.Message = e.Error()
		} else if b.runtimeID == now.runtimeID && b.platform == now.platform && b.version == now.version && b.self == now.self && time.Now().Before(b.expires) {
			for _, m := range now.Items {
				if m.ID != id {
					continue
				}
				if !m.Candidate {
					result.Message = m.Reason
					break
				}
				if selected[id] != m.Joined {
					break
				}
				if e = c.DB.WorkspaceLog(ctx, "cleanup", a, g, Receipt{ID: id, Result: "requested", Message: b.version}); e != nil {
					result.Message = "audit unavailable"
					break
				}
				if !time.Now().Before(b.expires) || ctx.Err() != nil {
					break
				}
				if e = c.Runtime.RemoveMember(ctx, a, g, id, b.self, b.runtimeID); e != nil {
					result.Result = "failed"
					result.Message = e.Error()
				} else {
					result.Result = "removed"
					result.Message = "ok"
				}
				break
			}
		}
		if e = c.DB.WorkspaceLog(context.WithoutCancel(ctx), "cleanup", a, g, result); e != nil {
			result.Message += " (audit failed)"
		}
		results = append(results, result)
	}
	return results, nil
}
