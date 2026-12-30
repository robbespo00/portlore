package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetect(t *testing.T) {
	home := t.TempDir()
	at := func(p string) string { return filepath.Join(home, p) }
	write(t, at("shop/package.json"), `{"name":"@acme/storefront","description":"Sells things"}`)
	write(t, at("shop/src/deep/x"), "")
	write(t, at("clips/frontend/package.json"), `{"name":"vite-project"}`)
	write(t, at("radar/pyproject.toml"), "[build-system]\nname = \"no\"\n[project]\nname = \"paper-radar\" # ok\n")
	write(t, at("radar/README.md"), "# Radar\n\n[![ci](x)](y)\n\nFinds **new** papers.\nMore.\n")
	write(t, at("tool/go.mod"), "module github.com/ada/tool\n\ngo 1.25\n")
	write(t, at("broken/package.json"), `{"name":`)
	write(t, at("loose/file"), "")

	tests := []struct{ dir, root, name, desc string }{
		{"shop/src/deep", "shop", "storefront", "Sells things"},
		{"clips/frontend", "clips/frontend", "clips/frontend", ""},
		{"radar", "radar", "paper-radar", "Finds new papers."},
		{"tool", "tool", "tool", ""},
		{"broken", "broken", "broken", ""},
	}
	for _, tt := range tests {
		got, ok := Detect(at(tt.dir), home)
		want := Project{Root: at(tt.root), Name: tt.name, Description: tt.desc}
		if !ok || got != want {
			t.Errorf("Detect(%s) = %+v, %v; want %+v", tt.dir, got, ok, want)
		}
	}

	write(t, at("package.json"), `{"name":"stray"}`)
	for _, dir := range []string{"loose", "."} {
		if got, ok := Detect(at(dir), home); ok {
			t.Errorf("Detect(%s) should stop at home, got %+v", dir, got)
		}
	}
}

func TestClip(t *testing.T) {
	if got := Clip("  a\n b ", 10); got != "a b" {
		t.Errorf("got %q", got)
	}
	got := Clip(strings.Repeat("è", 50), 20)
	if len(got) > 20 || !strings.HasSuffix(got, "è…") {
		t.Errorf("got %q", got)
	}
}
