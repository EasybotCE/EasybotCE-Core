package template

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Design is a declarative template authored in the visual editor. The server
// compiles it into a normal HTML template, so rendering, preview, versioning and
// validation all reuse the existing template pipeline instead of a second one.
type Design struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Version     string        `json:"version"`
	Item        DesignItem    `json:"item"`
	Layers      []DesignLayer `json:"layers"`
}

type DesignItem struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	NoServer bool   `json:"no_server,omitempty"`
}

// DesignLayer is one absolutely positioned element. Only the documented types
// are accepted; anything else is rejected rather than silently ignored.
type DesignLayer struct {
	ID           string  `json:"id"`
	Type         string  `json:"type"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	Width        float64 `json:"width"`
	Height       float64 `json:"height"`
	Text         string  `json:"text,omitempty"`
	FontSize     float64 `json:"fontSize,omitempty"`
	FontWeight   string  `json:"fontWeight,omitempty"`
	Color        string  `json:"color,omitempty"`
	Background   string  `json:"background,omitempty"`
	BorderRadius float64 `json:"borderRadius,omitempty"`
	Align        string  `json:"align,omitempty"`
	Src          string  `json:"src,omitempty"`
	// Variable renders a template value instead of static text, e.g. serverName.
	Variable string `json:"variable,omitempty"`
}

const (
	maxDesignLayers = 100
	maxDesignSide   = 4096
)

var designLayerTypes = map[string]bool{"text": true, "rect": true, "image": true}
var safeColorPattern = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|rgba?\([0-9.,% ]{3,40}\)|[a-zA-Z]{3,20}|transparent)$`)

// Allowed design variables mirror the render context the executor injects.
var allowedDesignVariables = map[string]bool{
	"serverName": true, "serverId": true, "userName": true, "userId": true,
	"playerName": true, "onlineCount": true, "now": true,
}

func validateDesign(design Design) error {
	if strings.TrimSpace(design.Name) == "" {
		return errors.New("design name is required")
	}
	if !versionPattern.MatchString(design.Version) {
		return fmt.Errorf("invalid semver version %q", design.Version)
	}
	if !idPattern.MatchString(design.Item.Key) {
		return fmt.Errorf("invalid item key %q", design.Item.Key)
	}
	if strings.TrimSpace(design.Item.Name) == "" {
		return errors.New("item name is required")
	}
	if design.Item.Width < 1 || design.Item.Height < 1 || design.Item.Width > maxDesignSide || design.Item.Height > maxDesignSide {
		return errors.New("item dimensions are outside the allowed range")
	}
	if len(design.Layers) == 0 {
		return errors.New("at least one layer is required")
	}
	if len(design.Layers) > maxDesignLayers {
		return fmt.Errorf("layer count exceeds %d", maxDesignLayers)
	}
	seen := map[string]bool{}
	for index, layer := range design.Layers {
		if !designLayerTypes[layer.Type] {
			return fmt.Errorf("layer %d: unsupported type %q", index, layer.Type)
		}
		if layer.ID != "" {
			if seen[layer.ID] {
				return fmt.Errorf("layer %d: duplicate id %q", index, layer.ID)
			}
			seen[layer.ID] = true
		}
		if !finite(layer.X, layer.Y, layer.Width, layer.Height) || layer.Width < 0 || layer.Height < 0 {
			return fmt.Errorf("layer %d: invalid geometry", index)
		}
		if layer.Align != "" && layer.Align != "left" && layer.Align != "center" && layer.Align != "right" {
			return fmt.Errorf("layer %d: invalid align %q", index, layer.Align)
		}
		if layer.FontWeight != "" && layer.FontWeight != "normal" && layer.FontWeight != "bold" {
			return fmt.Errorf("layer %d: invalid font weight", index)
		}
		if layer.Color != "" && !safeColorPattern.MatchString(layer.Color) {
			return fmt.Errorf("layer %d: invalid color", index)
		}
		if layer.Background != "" && !safeColorPattern.MatchString(layer.Background) {
			return fmt.Errorf("layer %d: invalid background", index)
		}
		if layer.Variable != "" && !allowedDesignVariables[layer.Variable] {
			return fmt.Errorf("layer %d: unsupported variable %q", index, layer.Variable)
		}
		if layer.Type == "image" && !isSafeAssetPath(layer.Src) {
			return fmt.Errorf("layer %d: image source must be a relative asset path", index)
		}
		if len(layer.Text) > 4000 {
			return fmt.Errorf("layer %d: text exceeds the length limit", index)
		}
	}
	return nil
}

func finite(values ...float64) bool {
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

// isSafeAssetPath accepts only relative, slash-separated paths without parent
// references so an image layer cannot read outside the template directory.
func isSafeAssetPath(src string) bool {
	if src == "" || strings.Contains(src, "\\") || strings.HasPrefix(src, "/") || strings.Contains(src, "..") {
		return false
	}
	if strings.Contains(src, ":") || strings.HasPrefix(strings.ToLower(src), "data:") || strings.HasPrefix(strings.ToLower(src), "http") {
		return false
	}
	return true
}

// CompileDesign renders the design into a self-contained HTML item plus the
// manifest entry. Output is deterministic so previews and versions are stable.
func CompileDesign(design Design) (Loaded, error) {
	if err := validateDesign(design); err != nil {
		return Loaded{}, err
	}
	var page strings.Builder
	page.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><style>\n")
	page.WriteString("html,body{margin:0;padding:0;overflow:hidden;background:transparent}\n")
	page.WriteString(fmt.Sprintf(".canvas{position:relative;width:%dpx;height:%dpx;overflow:hidden}\n", design.Item.Width, design.Item.Height))
	page.WriteString(".layer{position:absolute;box-sizing:border-box;white-space:pre-wrap;overflow:hidden}\n")
	page.WriteString(".layer.text{display:flex;align-items:center}\n")
	page.WriteString(".layer img{width:100%;height:100%;object-fit:contain;display:block}\n")
	page.WriteString("</style></head><body><div class=\"canvas\">\n")
	for _, layer := range design.Layers {
		style := layerStyle(layer)
		switch layer.Type {
		case "text":
			content := html.EscapeString(layer.Text)
			if layer.Variable != "" {
				content = "{{" + layer.Variable + "}}"
			}
			fmt.Fprintf(&page, "<div class=\"layer text\" style=\"%s\">%s</div>\n", style, content)
		case "rect":
			fmt.Fprintf(&page, "<div class=\"layer\" style=\"%s\"></div>\n", style)
		case "image":
			fmt.Fprintf(&page, "<div class=\"layer\" style=\"%s\"><img src=\"%s\" alt=\"\"></div>\n", style, html.EscapeString(layer.Src))
		}
	}
	page.WriteString("</div>\n")
	// Expose the server-scoped render context for variable substitution and for
	// templates that need finer control than {{variable}} tokens.
	page.WriteString(`<script>
(function(){
  var ctx = window.__EASYBOT_CONTEXT__ || {};
  ctx.onlineCount = (ctx.players || []).length;
  window.__EASYBOT_CONTEXT__ = ctx;
  function substitute(node){
    var text = node.textContent;
    if (text.indexOf('{{') < 0) return;
    node.textContent = text.replace(/\{\{\s*([a-zA-Z][a-zA-Z0-9_]*)\s*\}\}/g, function(match, key){
      var value = ctx[key];
      return value === undefined || value === null ? '' : String(value);
    });
  }
  var nodes = document.querySelectorAll('.layer.text');
  for (var i = 0; i < nodes.length; i++) substitute(nodes[i]);
})();
</script>
</body></html>
`)
	manifest := Manifest{
		SchemaVersion: SchemaVersion,
		ID:            design.Item.Key,
		Name:          design.Name,
		Version:       design.Version,
		Description:   design.Description,
		Items: []Item{{
			Key:      design.Item.Key,
			Name:     design.Item.Name,
			Path:     "index.html",
			Width:    design.Item.Width,
			Height:   design.Item.Height,
			NoServer: design.Item.NoServer,
		}},
	}
	return Loaded{Manifest: manifest, Files: map[string][]byte{"index.html": []byte(page.String())}}, nil
}

func layerStyle(layer DesignLayer) string {
	parts := []string{
		fmt.Sprintf("left:%gpx", layer.X),
		fmt.Sprintf("top:%gpx", layer.Y),
		fmt.Sprintf("width:%gpx", layer.Width),
		fmt.Sprintf("height:%gpx", layer.Height),
	}
	if layer.Color != "" {
		parts = append(parts, "color:"+layer.Color)
	}
	if layer.Background != "" {
		parts = append(parts, "background:"+layer.Background)
	}
	if layer.BorderRadius > 0 {
		parts = append(parts, fmt.Sprintf("border-radius:%gpx", layer.BorderRadius))
	}
	if layer.FontSize > 0 {
		parts = append(parts, fmt.Sprintf("font-size:%gpx", layer.FontSize))
	}
	if layer.FontWeight != "" {
		parts = append(parts, "font-weight:"+layer.FontWeight)
	}
	if layer.Align != "" {
		mapped := map[string]string{"left": "flex-start", "center": "center", "right": "flex-end"}[layer.Align]
		parts = append(parts, "justify-content:"+mapped, "text-align:"+layer.Align)
	}
	// A rect without a border still needs a visible boundary.
	if layer.Type == "rect" && layer.Background == "" && layer.Color == "" {
		parts = append(parts, "background:#00000022")
	}
	return strings.Join(parts, ";")
}

// DesignToJSON normalizes a design for storage and comparison.
func DesignToJSON(design Design) ([]byte, error) {
	sort.SliceStable(design.Layers, func(i, j int) bool { return design.Layers[i].ID < design.Layers[j].ID })
	return json.Marshal(design)
}
