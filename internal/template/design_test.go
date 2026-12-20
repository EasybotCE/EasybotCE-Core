package template

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompileDesignValid(t *testing.T) {
	design := Design{
		Name: "状态卡片", Version: "1.0.0",
		Item: DesignItem{Key: "status", Name: "状态", Width: 320, Height: 180},
		Layers: []DesignLayer{
			{ID: "title", Type: "text", X: 16, Y: 16, Width: 288, Height: 40, Text: "服务器状态", FontSize: 24, FontWeight: "bold", Color: "#ffffff", Align: "left"},
			{ID: "count", Type: "text", X: 16, Y: 70, Width: 288, Height: 32, Variable: "onlineCount", FontSize: 20, Color: "#cfe0ff", Align: "center"},
			{ID: "panel", Type: "rect", X: 0, Y: 0, Width: 320, Height: 180, Background: "#2458a6", BorderRadius: 12},
		},
	}
	loaded, err := CompileDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Manifest.ID != "status" || len(loaded.Manifest.Items) != 1 || loaded.Manifest.Items[0].Path != "index.html" {
		t.Fatalf("unexpected manifest: %#v", loaded.Manifest)
	}
	html := string(loaded.Files["index.html"])
	for _, want := range []string{"<div class=\"canvas\"", "320px", "180px", "{{onlineCount}}", "border-radius:12px", "font-weight:bold", "justify-content:center"} {
		if !strings.Contains(html, want) {
			t.Fatalf("compiled html missing %q", want)
		}
	}
	if !strings.Contains(html, "text-align:center") {
		t.Fatal("align not applied")
	}
}

func TestCompileDesignRejectsUnsafeInput(t *testing.T) {
	valid := Design{
		Name: "卡片", Version: "1.0.0",
		Item:   DesignItem{Key: "card", Name: "卡片", Width: 200, Height: 100},
		Layers: []DesignLayer{{ID: "a", Type: "text", X: 0, Y: 0, Width: 100, Height: 20, Text: "x"}},
	}
	cases := []struct {
		name    string
		mutate  func(*Design)
		wantErr string
	}{
		{"bad type", func(d *Design) { d.Layers[0].Type = "script" }, "unsupported type"},
		{"bad variable", func(d *Design) { d.Layers[0].Variable = "system" }, "unsupported variable"},
		{"bad color", func(d *Design) { d.Layers[0].Color = "url(javascript:alert(1))" }, "invalid color"},
		{"bad geometry", func(d *Design) { d.Layers[0].Width = -5 }, "invalid geometry"},
		{"bad align", func(d *Design) { d.Layers[0].Align = "diagonal" }, "invalid align"},
		{"duplicate id", func(d *Design) {
			d.Layers = append(d.Layers, DesignLayer{ID: "a", Type: "text", X: 0, Y: 0, Width: 10, Height: 10})
		}, "duplicate id"},
		{"no layers", func(d *Design) { d.Layers = nil }, "at least one layer"},
		{"bad version", func(d *Design) { d.Version = "1.0" }, "invalid semver"},
		{"remote image", func(d *Design) { d.Layers[0].Type = "image"; d.Layers[0].Src = "https://example.com/x.png" }, "relative asset path"},
		{"parent image", func(d *Design) { d.Layers[0].Type = "image"; d.Layers[0].Src = "../escape.png" }, "relative asset path"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			design := valid
			// Layers is a slice: copy it so one case cannot mutate the shared
			// backing array and change the next case's baseline.
			design.Layers = append([]DesignLayer(nil), valid.Layers...)
			test.mutate(&design)
			_, err := CompileDesign(design)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("expected error containing %q, got %v", test.wantErr, err)
			}
		})
	}
}

func TestCompileDesignNoServerItem(t *testing.T) {
	design := Design{
		Name: "问候", Version: "1.0.0",
		Item:   DesignItem{Key: "hello", Name: "问候", Width: 100, Height: 50, NoServer: true},
		Layers: []DesignLayer{{ID: "a", Type: "text", X: 0, Y: 0, Width: 100, Height: 20, Text: "你好 {sender}"}},
	}
	loaded, err := CompileDesign(design)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Manifest.Items[0].NoServer {
		t.Fatal("no_server flag not carried into the manifest")
	}
	data, err := DesignToJSON(design)
	if err != nil {
		t.Fatal(err)
	}
	var round Design
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatal(err)
	}
	if len(round.Layers) != 1 {
		t.Fatalf("design json round trip lost layers: %#v", round)
	}
}
