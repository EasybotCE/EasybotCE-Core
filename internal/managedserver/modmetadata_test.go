package managedserver

import (
	"archive/zip"
	"bytes"
	"context"
	"testing"
)

func makeModuleZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, content := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestModuleMetadataParsing(t *testing.T) {
	ctx := context.Background()
	m, _, _ := newModuleTestManager(t, "paper")
	modules := map[string][]byte{
		"Bukkit.jar":   makeModuleZip(t, map[string]string{"plugin.yml": "name: DemoPlugin\nversion: 1.2.3\nmain: com.example.Demo\ndescription: 演示插件\nauthors:\n  - Alice\n  - Bob\ndepend:\n  - Vault\nsoftdepend: [ProtocolLib, PlaceholderAPI]\n"}),
		"Fabric.jar":   makeModuleZip(t, map[string]string{"fabric.mod.json": `{"id":"demo_fabric","name":"Demo Fabric","version":"2.0.0","description":"fabric mod","authors":["Carol"],"depends":{"minecraft":">=1.20","fabricloader":">=0.15"}}`}),
		"Quilt.jar":    makeModuleZip(t, map[string]string{"quilt.mod.json": `{"quilt_loader":{"id":"demo_quilt","version":"0.5.0","metadata":{"name":"Demo Quilt","description":"quilt mod","contributors":{"Dave":"Author"}},"depends":[{"id":"quilt_loader"}]}}`}),
		"Forge.jar":    makeModuleZip(t, map[string]string{"META-INF/mods.toml": "modLoader=\"javafml\"\n[[mods]]\nmodId=\"demo_forge\"\ndisplayName=\"Demo Forge\"\nversion=\"3.1.0\"\ndescription=\"forge mod\"\nauthors=\"Eve, Frank\"\n[[dependencies.demo_forge]]\nmodId=\"forge\"\n[[dependencies.demo_forge]]\nmodId=\"minecraft\"\n"}),
		"Velocity.jar": makeModuleZip(t, map[string]string{"velocity-plugin.json": `{"id":"demo_velocity","name":"Demo Velocity","version":"4.0.0","description":"velocity plugin","authors":["Grace"],"dependencies":[{"id":"luckperms"}]}`}),
		"Plain.jar":    makeModuleZip(t, map[string]string{"readme.txt": "no metadata"}),
	}
	for name, data := range modules {
		if _, err := m.UploadModule(ctx, "srv", ModulePlugins, name, bytes.NewReader(data)); err != nil {
			t.Fatalf("upload %s: %v", name, err)
		}
	}
	items, err := m.ListModules(ctx, "srv", ModulePlugins)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ModuleFile{}
	for _, item := range items {
		byName[item.Name] = item
	}
	bukkit := byName["Bukkit.jar"].Meta
	if bukkit == nil || bukkit.Name != "DemoPlugin" || bukkit.Version != "1.2.3" || bukkit.Description != "演示插件" || bukkit.Source != "plugin.yml" || len(bukkit.Authors) != 2 || bukkit.Authors[1] != "Bob" || len(bukkit.Dependencies) != 3 || bukkit.Dependencies[0] != "Vault" {
		t.Fatalf("bukkit meta = %#v", bukkit)
	}
	fabric := byName["Fabric.jar"].Meta
	if fabric == nil || fabric.ID != "demo_fabric" || fabric.Name != "Demo Fabric" || fabric.Version != "2.0.0" || len(fabric.Authors) != 1 || fabric.Authors[0] != "Carol" || len(fabric.Dependencies) != 2 {
		t.Fatalf("fabric meta = %#v", fabric)
	}
	quilt := byName["Quilt.jar"].Meta
	if quilt == nil || quilt.ID != "demo_quilt" || quilt.Name != "Demo Quilt" || quilt.Version != "0.5.0" || len(quilt.Dependencies) != 1 {
		t.Fatalf("quilt meta = %#v", quilt)
	}
	forge := byName["Forge.jar"].Meta
	if forge == nil || forge.ID != "demo_forge" || forge.Name != "Demo Forge" || forge.Version != "3.1.0" || len(forge.Authors) != 2 || len(forge.Dependencies) != 2 {
		t.Fatalf("forge meta = %#v", forge)
	}
	velocity := byName["Velocity.jar"].Meta
	if velocity == nil || velocity.ID != "demo_velocity" || velocity.Version != "4.0.0" || len(velocity.Authors) != 1 || len(velocity.Dependencies) != 1 {
		t.Fatalf("velocity meta = %#v", velocity)
	}
	if plain := byName["Plain.jar"].Meta; plain != nil {
		t.Fatalf("plain jar metadata = %#v", plain)
	}
}
