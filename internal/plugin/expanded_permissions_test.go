package plugin

import (
	"context"
	"path/filepath"
	"testing"
)

func TestLogsPermissionIsSupportedAndGrantedSeparately(t *testing.T) {
	if !SupportedPermission("logs") || !SupportedPermission("server") || SupportedPermission("not_a_permission") {
		t.Fatal("supported permission table does not include the expanded host APIs")
	}
	root := t.TempDir()
	writePluginWithPermissions(t, root, "expanded", "main.js", []string{"log", "logs", "server"})
	m, err := NewManager(filepath.Join(root, "installed"), &FileRepository{Path: filepath.Join(root, "state.json")}, &fakeRuntime{}, nil, fakeServerRepository{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.Install(ctx, Source{Path: filepath.Join(root, "expanded")}); err != nil {
		t.Fatal(err)
	}
	// 声明 logs/server 不等于授予；绑定只授予 logs 时，运行时只暴露 logs。
	if _, err := m.Bind(ctx, "server-a", "expanded", BindingRequest{Enabled: true, GrantedPermissions: []string{"logs"}}); err != nil {
		t.Fatal(err)
	}
	rt := &fakeRuntime{}
	m.runtime = rt
	if err := m.EnableForServer(ctx, "server-a", "expanded"); err != nil {
		t.Fatal(err)
	}
	if len(rt.hosts) != 1 {
		t.Fatalf("starts=%d", len(rt.hosts))
	}
	permissions := rt.hosts[0].Permissions
	if !permissions["logs"] || permissions["log"] || permissions["server"] {
		t.Fatalf("granted permissions = %#v", permissions)
	}
}
