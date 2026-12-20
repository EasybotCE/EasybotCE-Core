package template

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

func validateRelativePath(name string) error {
	if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || path.IsAbs(name) {
		return fmt.Errorf("must be a relative slash-separated path")
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != name {
		return fmt.Errorf("path traversal or non-canonical path")
	}
	if strings.ContainsRune(name, 0) {
		return fmt.Errorf("invalid path")
	}
	if strings.ToLower(filepath.Ext(name)) != ".html" {
		return fmt.Errorf("entry must be .html")
	}
	return nil
}
