package rendering

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRequestRejectsEscapingPath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	req := RenderRequest{TemplateRoot: root, ItemPath: "../outside.html", Width: 100, Height: 100}
	if err := validateRequest(req); err == nil {
		t.Fatal("expected escaping path rejection")
	}
}
func TestValidateRequestAcceptsHTML(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	req := RenderRequest{TemplateRoot: root, ItemPath: "index.html", Width: 100, Height: 100}
	if err := validateRequest(req); err != nil {
		t.Fatal(err)
	}
}
