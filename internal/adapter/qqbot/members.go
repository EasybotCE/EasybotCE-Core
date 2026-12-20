package qqbot

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"easybot/internal/model"
)

type groupMember struct {
	ID     string `json:"member_openid"`
	Name   string `json:"username"`
	Role   string `json:"member_role"`
	Joined string `json:"joined_at"`
	Bot    *bool  `json:"bot"`
}

func (v groupMember) member() model.Member {
	m := model.Member{ID: v.ID, Name: v.Name, Role: v.Role}
	if v.Bot != nil {
		m.Bot = *v.Bot
		if t, e := time.Parse(time.RFC3339, v.Joined); e == nil && !t.After(time.Now()) {
			m.Joined = t.Unix()
		}
	}
	return m
}

func (r *QQRuntime) groupRequest(ctx context.Context, group, path string, body, out any) error {
	if r.Status().State != StateConnected {
		return errors.New("QQ Bot 未连接")
	}
	if group == "" || group == "." || group == ".." {
		return errors.New("群 OpenID 无效")
	}
	token, err := r.accessToken(ctx)
	if err != nil {
		return err
	}
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	err = r.request(ctx, method, r.config.APIBase+"/v2/groups/"+url.PathEscape(group)+"/"+path, body, out, token)
	if err != nil {
		for code, reason := range map[string]string{"11253": "QQ 群成员接口仅对白名单机器人开放", "40103012": "请群主授权移除群成员", "40103011": "请在机器人管理端开启移除群成员权限"} {
			if strings.Contains(err.Error(), code) {
				return errors.New(reason + " (" + code + ")")
			}
		}
	}
	return err
}

func (r *QQRuntime) Members(ctx context.Context, group string) ([]model.Member, error) {
	out := []model.Member{}
	seen, cursors := map[string]bool{}, map[string]bool{}
	cursor := ""
	for page := 0; page < 100; page++ {
		var response struct {
			Items []groupMember `json:"members"`
			Next  string        `json:"next_cursor"`
		}
		if err := r.groupRequest(ctx, group, "members?cursor="+url.QueryEscape(cursor), nil, &response); err != nil {
			return nil, err
		}
		if response.Items == nil {
			return nil, errors.New("没有收到群成员列表")
		}
		for _, v := range response.Items {
			if v.ID == "" || seen[v.ID] {
				return nil, errors.New("群成员 OpenID 缺失或重复")
			}
			seen[v.ID] = true
			out = append(out, v.member())
		}
		cursor = response.Next
		if cursor == "" {
			return out, nil
		}
		if cursors[cursor] {
			return nil, errors.New("成员列表分页游标重复")
		}
		cursors[cursor] = true
	}
	return nil, errors.New("群成员列表超过查询上限")
}

func (r *QQRuntime) CheckMembers(ctx context.Context, group, target string) (model.MembershipCheck, error) {
	check := model.MembershipCheck{Platform: "qqbot", RuntimeID: r.runtimeID}
	var state struct {
		ID          string `json:"member_openid"`
		Role        string `json:"member_role"`
		Permissions []struct {
			Permission string `json:"permission"`
			Authorized bool   `json:"group_authorized"`
		} `json:"admin_permissions"`
	}
	if err := r.groupRequest(ctx, group, "bot_state", nil, &state); err != nil {
		return check, err
	}
	if state.ID == "" {
		return check, errors.New("无法核实机器人 OpenID")
	}
	check.Self = state.ID
	for _, p := range state.Permissions {
		if p.Permission == "remove_member" && p.Authorized && (state.Role == "admin" || state.Role == "owner") {
			check.CanRemove = true
		}
	}
	if target == "" {
		rows, err := r.Members(ctx, group)
		check.Members = rows
		return check, err
	}
	if target == "." || target == ".." || target == state.ID {
		return check, errors.New("目标成员无效")
	}
	var v groupMember
	if err := r.groupRequest(ctx, group, "members/"+url.PathEscape(target), nil, &v); err != nil {
		return check, err
	}
	if v.ID != target {
		return check, errors.New("群成员 OpenID 不匹配")
	}
	check.Members = []model.Member{v.member()}
	return check, nil
}

func (r *QQRuntime) RemoveMember(ctx context.Context, group, user, self, runtimeID string) error {
	if runtimeID == "" || runtimeID != r.runtimeID {
		return errors.New("机器人连接已变化")
	}
	if user == "" || self == "" || user == self {
		return errors.New("目标成员无效")
	}
	var out struct {
		Result string `json:"remove_members_result"`
	}
	// One ID per request keeps platform results attributable to individual reviews.
	if err := r.groupRequest(ctx, group, "batch_remove_members", map[string][]string{"member_openids": {user}}, &out); err != nil {
		return err
	}
	if out.Result != "success" {
		return errors.New("QQ 未确认移除成功")
	}
	return nil
}
