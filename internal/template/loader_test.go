package template

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestManifestValidation(t *testing.T) {
	m, err := DecodeManifest(strings.NewReader(`{"schemaVersion":1,"id":"stats-v1","name":"Stats","version":"1.2.3","items":[{"key":"main","name":"Main","path":"index.html","width":800,"height":600}]}`))
	if err != nil || m.ID != "stats-v1" {
		t.Fatalf("decode: %#v %v", m, err)
	}
	if _, err = DecodeManifest(strings.NewReader(`{"schemaVersion":1,"id":"../bad","name":"x","version":"1.0.0","items":[]}`)); err == nil {
		t.Fatal("expected invalid manifest")
	}
}
func TestZIPRejectsTraversalAndLoadsSafeArchive(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, v := range map[string]string{"manifest.json": `{"schemaVersion":1,"id":"demo","name":"Demo","version":"1.0.0","items":[{"key":"main","name":"Main","path":"index.html"}]}`, "index.html": "<html>ok</html>"} {
		f, e := w.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		_, _ = f.Write([]byte(v))
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	got, e := LoadZIP(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	if string(got.Files["index.html"]) != "<html>ok</html>" {
		t.Fatal("unexpected content")
	}
	var bad bytes.Buffer
	w = zip.NewWriter(&bad)
	f, _ := w.Create("../evil")
	_, _ = f.Write([]byte("x"))
	_ = w.Close()
	if _, e = LoadZIP(bytes.NewReader(bad.Bytes()), int64(bad.Len())); e == nil {
		t.Fatal("expected traversal rejection")
	}
}
