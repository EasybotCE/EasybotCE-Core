package application

import (
	"context"
	"easybot/internal/model"
	"easybot/internal/store"
	"errors"
	"testing"
	"time"
)

func TestRetentionRulesAndExemptions(t *testing.T) {
	anyRule := RetainRule{Op: "any", Servers: []string{"a", "b"}}
	all := RetainRule{Op: "all", Servers: []string{"a", "b"}}
	n := RetainRule{Op: "atLeast", Servers: []string{"a", "b", "c"}, N: 2}
	combo := RetainRule{Op: "all", Children: []RetainRule{anyRule, n}}
	b := map[string]bool{"a": true, "c": true}
	for _, tc := range []struct {
		rule RetainRule
		want bool
	}{{anyRule, true}, {all, false}, {n, true}, {combo, true}} {
		if e := tc.rule.Validate(map[string]bool{}, 1); e != nil {
			t.Fatal(e)
		}
		if ok, _ := tc.rule.Match(b); ok != tc.want {
			t.Fatal(tc)
		}
	}
	for _, invalid := range []RetainRule{{Op: "all"}, {Op: "atLeast", Servers: []string{"a", "a"}, N: 2}, {Op: "atLeast", Servers: []string{"a"}, N: 2}} {
		if invalid.Validate(map[string]bool{}, 1) == nil {
			t.Fatal(invalid)
		}
	}
	p := CleanupPolicy{Rule: combo, Exempt: []string{"7"}, Grace: 24}
	now := time.Now()
	for _, m := range []model.Member{{ID: "7", Name: "Exempt", Role: "member", Joined: 1}, {ID: "8", Role: "owner", Name: "Owner", Joined: 1}, {ID: "9", Role: "member", Name: "Bot", Bot: true, Joined: 1}, {ID: "10", Name: "New", Role: "member", Joined: now.Unix()}, {ID: "11", Name: "Missing join time", Role: "member"}} {
		if p.Review(m, nil, false, true, now).Candidate {
			t.Fatalf("protected: %+v", m)
		}
	}
}

type testMembers struct {
	users []model.Member
	calls []string
}

func (m *testMembers) GroupMembers(context.Context, string, string) ([]model.Member, string, error) {
	return m.users, "bot", nil
}
func (m *testMembers) CheckMembers(context.Context, string, string, string) (model.MembershipCheck, error) {
	return model.MembershipCheck{Platform: "qq", Self: "bot", Members: m.users, CanRemove: m.users[0].Role == "admin"}, nil
}
func (m *testMembers) RemoveMember(_ context.Context, _, _, id, _, _ string) error {
	m.calls = append(m.calls, id)
	if id == "deny" {
		return errors.New("denied")
	}
	return nil
}
func TestCleanupRechecksCurrentState(t *testing.T) {
	ctx := context.Background()
	db, e := store.Open(t.TempDir() + "/test.db")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	save := func(kind string) string {
		v, e := db.Save(ctx, model.Record{Kind: kind, Name: kind, Enabled: true, Detail: "{}"})
		if e != nil {
			t.Fatal(e)
		}
		return v.ID
	}
	a, sid := save("adapters"), save("servers")
	if e = db.ObserveSocialGroup(ctx, model.SocialGroup{AdapterID: a, PeerType: "group", PeerID: "g", Name: "Group"}); e != nil {
		t.Fatal(e)
	}
	link := model.ServerSocialGroup{AdapterID: a, PeerType: "group", PeerID: "g", Linked: true, Enabled: true}
	if e = db.SetServerSocialGroup(ctx, sid, link); e != nil {
		t.Fatal(e)
	}
	m := &testMembers{users: []model.Member{{ID: "bot", Role: "admin", Bot: true}}}
	for _, id := range []string{"bound", "admin", "deny", "remove"} {
		m.users = append(m.users, model.Member{ID: id, Name: id, Joined: 1, Role: "member"})
	}
	c := Cleanup{DB: db, Runtime: m}
	p := CleanupPolicy{Rule: RetainRule{Op: "any", Servers: []string{sid}}}
	if e = c.Save(ctx, a, "g", p); e != nil {
		t.Fatal(e)
	}
	b, e := c.Preview(ctx, a, "g")
	if e != nil {
		t.Fatal(e)
	}
	challenge, e := db.CreateBindingChallenge(ctx, "p", sid, "", time.Minute, 5)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ConfirmBindingForServer(ctx, sid, challenge.Code, "onebot11", "bound", "", ""); e != nil {
		t.Fatal(e)
	}
	m.users[2].Role = "admin"
	receipts, e := c.Execute(ctx, a, "g", b.Token, []string{"bound", "admin", "deny", "remove"})
	if e != nil || len(m.calls) != 2 || len(receipts) != 4 || receipts[0].Result != "skipped" || receipts[1].Result != "skipped" || receipts[2].Result != "failed" || receipts[3].Result != "removed" {
		t.Fatal(receipts, m.calls, e)
	}
	if _, e = c.Execute(ctx, a, "g", b.Token, []string{"remove"}); e == nil {
		t.Fatal("reused preview")
	}
	for _, change := range []string{"permission", "rejoin", "policy", "link"} {
		m.users[0].Role = "admin"
		b, e = c.Preview(ctx, a, "g")
		if e != nil {
			t.Fatal(e)
		}
		if change == "permission" {
			m.users[0].Role = "member"
		} else if change == "rejoin" {
			m.users[4].Joined++
		} else if change == "policy" {
			if e = db.State(ctx, "cleanup", a, "g", &p); e != nil {
				t.Fatal(e)
			}
			if e = c.Save(ctx, a, "g", p); e != nil {
				t.Fatal(e)
			}
		} else {
			link.Enabled = false
			if e = db.SetServerSocialGroup(ctx, sid, link); e != nil {
				t.Fatal(e)
			}
		}
		if rows, e := c.Execute(ctx, a, "g", b.Token, []string{"remove"}); e != nil || rows[0].Result != "skipped" || len(m.calls) != 2 {
			t.Fatal(change, rows, e)
		}
	}
}
