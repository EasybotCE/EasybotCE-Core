package onebot11

import (
	"context"
	"easybot/internal/adapter/qqbot"
	"easybot/internal/model"
	"errors"
	"math"
	"strconv"
	"time"
)

func (m *Manager) GroupMembers(ctx context.Context, id, group string) ([]model.Member, string, error) {
	if q, ok := m.get(id).(*qqbot.QQRuntime); ok {
		members, err := q.Members(ctx, group)
		return members, "", err
	}
	gid, err := numberID(group)
	if err != nil {
		return nil, "", err
	}
	r, ok := m.get(id).(*Runtime)
	if !ok || r.Status().State != StateConnected {
		return nil, "", errors.New("需要在线的 OneBot11 账号")
	}
	self := r.Status().SelfID
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	packet, e := r.call(ctx, "get_group_member_list", map[string]any{"group_id": gid})
	if e != nil {
		return nil, "", e
	}
	list, ok := packet["data"].([]any)
	if !ok {
		return nil, "", errors.New("成员列表不可用")
	}
	members, err := m.parseMembers(list, group, self)
	return members, self, err
}

func numberID(value string) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 || n > 9007199254740991 || strconv.FormatInt(n, 10) != value {
		return 0, errors.New("OneBot 数字 ID 无效")
	}
	return n, nil
}
func (m *Manager) parseMembers(list []any, group, self string) ([]model.Member, error) {
	bots := map[string]bool{self: true}
	m.mu.RLock()
	for _, item := range m.items {
		if bot, ok := item.(*Runtime); ok {
			bots[bot.Status().SelfID] = true
		}
	}
	m.mu.RUnlock()
	seen := map[string]bool{}
	out := []model.Member{}
	for _, item := range list {
		row, ok := item.(map[string]any)
		uid := dataString(row, "user_id")
		_, err := numberID(uid)
		for _, key := range []string{"group_id", "user_id", "join_time"} {
			if n, isNumber := row[key].(float64); isNumber && math.Trunc(n) != n {
				return nil, errors.New("成员资料无效")
			}
		}
		if !ok || err != nil || seen[uid] || dataString(row, "group_id") != group {
			return nil, errors.New("群成员身份不完整")
		}
		seen[uid] = true
		joined, _ := strconv.ParseInt(dataString(row, "join_time"), 10, 64)
		if joined < 0 || joined > time.Now().Unix() {
			joined = 0
		}
		name, _ := row["nickname"].(string)
		role, _ := row["role"].(string)
		out = append(out, model.Member{ID: uid, Name: name, Role: role, Joined: joined, Bot: bots[uid] || row["is_bot"] == true || row["bot"] == true})
	}
	return out, nil
}

func (m *Manager) CheckMembers(ctx context.Context, id, group, target string) (model.MembershipCheck, error) {
	if q, ok := m.get(id).(*qqbot.QQRuntime); ok {
		return q.CheckMembers(ctx, group, target)
	}
	var check model.MembershipCheck
	r, ok := m.get(id).(*Runtime)
	if !ok || r.Status().State != StateConnected {
		return check, errors.New("OneBot11 未连接")
	}
	check.Self = r.Status().SelfID
	check.Platform = "qq"
	gid, err := numberID(group)
	if err != nil {
		return check, err
	}
	if target == "" {
		check.Members, _, err = m.GroupMembers(ctx, id, group)
		if err != nil {
			return check, err
		}
	} else {
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		for _, uid := range []string{check.Self, target} {
			n, err := numberID(uid)
			if err != nil {
				return check, err
			}
			packet, err := r.call(ctx, "get_group_member_info", map[string]any{"group_id": gid, "user_id": n, "no_cache": true})
			if err != nil {
				return check, err
			}
			rows, err := m.parseMembers([]any{packet["data"]}, group, check.Self)
			if err != nil || rows[0].ID != uid {
				return check, errors.New("成员身份核验失败")
			}
			check.Members = append(check.Members, rows[0])
		}
	}
	for _, v := range check.Members {
		if v.ID == check.Self && (v.Role == "owner" || v.Role == "admin") {
			check.CanRemove = true
		}
	}
	return check, nil
}
func (m *Manager) RemoveMember(ctx context.Context, id, group, user, self, runtimeID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if q, ok := m.get(id).(*qqbot.QQRuntime); ok {
		return q.RemoveMember(ctx, group, user, self, runtimeID)
	}
	if runtimeID != "" {
		return errors.New("机器人协议已变化")
	}
	gid, err := numberID(group)
	if err != nil {
		return err
	}
	uid, err := numberID(user)
	if err != nil {
		return err
	}
	r, ok := m.get(id).(*Runtime)
	if !ok || r.Status().State != StateConnected || r.Status().SelfID != self || self == "" || user == self {
		return errors.New("机器人身份已变化")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	packet, e := r.call(ctx, "set_group_kick", map[string]any{"group_id": gid, "user_id": uid, "reject_add_request": false})
	if e != nil {
		return e
	}
	if dataString(packet, "status") != "ok" || dataString(packet, "retcode") != "0" {
		return errors.New("未收到平台成功回执")
	}
	return nil
}
