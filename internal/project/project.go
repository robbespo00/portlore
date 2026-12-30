// Package project works out which project a directory belongs to and what that
// project calls itself.
package project

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Project describes the source tree a server was started from.
type Project struct {
	Root        string
	Name        string
	Description string
}

const (
	maxDepth       = 8
	maxFileSize    = 256 << 10
	maxDescription = 180
)

type manifest struct {
	file string
	read func(data string) (name, description string)
}

// manifests are checked in order; the first one present wins.
var manifests = []manifest{
	{"package.json", readPackageJSON},
	{"pyproject.toml", tomlReader("project", "tool.poetry")},
	{"Cargo.toml", tomlReader("package")},
	{"go.mod", readGoMod},
	{"composer.json", readPackageJSON},
	{"Gemfile", nil},
	{"mix.exs", nil},
	{"deno.json", readPackageJSON},
	{"requirements.txt", nil},
	{"compose.yaml", nil},
	{"docker-compose.yml", nil},
	{"index.html", nil},
	{".git", nil},
}

// genericNames say nothing about the project: scaffolding defaults and the
// usual names for halves of a monorepo.
var genericNames = []string{
	"", "app", "my-app", "myapp", "web", "website", "frontend", "backend", "client", "server",
	"api", "ui", "src", "site", "docs", "vite-project", "example", "test", "main", "root", "workspace",
}

// Detect finds the project that contains dir. It never looks at or above the
// home directory, so a server started from ~ belongs to no project.
func Detect(dir, home string) (Project, bool) {
	dir = filepath.Clean(dir)
	for range maxDepth {
		if dir == "/" || dir == "." || dir == home {
			return Project{}, false
		}
		for _, m := range manifests {
			path := filepath.Join(dir, m.file)
			if _, err := os.Stat(path); err != nil {
				continue
			}
			p := Project{Root: dir}
			if m.read != nil {
				p.Name, p.Description = m.read(readFile(path))
			}
			p.Name = betterName(p.Name, dir)
			if p.Description == "" {
				p.Description = readmeSummary(dir)
			}
			p.Description = Clip(p.Description, maxDescription)
			return p, true
		}
		dir = filepath.Dir(dir)
	}
	return Project{}, false
}

// betterName falls back to directory names when the declared name is generic,
// so two "frontend" folders can still be told apart.
func betterName(name, dir string) string {
	if _, short, scoped := strings.Cut(name, "/"); scoped && strings.HasPrefix(name, "@") {
		if !generic(short) {
			return short
		}
		name = short
	}
	if !generic(name) {
		return name
	}
	base := filepath.Base(dir)
	if generic(base) {
		return filepath.Base(filepath.Dir(dir)) + "/" + base
	}
	return base
}

func generic(name string) bool {
	return slices.Contains(genericNames, strings.ToLower(name))
}

func readPackageJSON(data string) (string, string) {
	var pkg struct{ Name, Description string }
	_ = json.Unmarshal([]byte(data), &pkg) // a broken manifest just has no name
	return pkg.Name, pkg.Description
}

func readGoMod(data string) (string, string) {
	for line := range strings.Lines(data) {
		if module, ok := strings.CutPrefix(line, "module "); ok {
			return filepath.Base(strings.Trim(strings.TrimSpace(module), `"`)), ""
		}
	}
	return "", ""
}

// tomlReader extracts name and description from the given tables. Both are
// plain one-line strings in practice, so a full TOML parser is not needed.
func tomlReader(tables ...string) func(string) (string, string) {
	return func(data string) (name, description string) {
		inTable := false
		for line := range strings.Lines(data) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inTable = slices.Contains(tables, strings.Trim(line, "[] "))
				continue
			}
			key, value, ok := strings.Cut(line, "=")
			if !inTable || !ok {
				continue
			}
			value = strings.TrimSpace(value)
			if len(value) < 2 || (value[0] != '"' && value[0] != '\'') {
				continue
			}
			end := strings.IndexByte(value[1:], value[0])
			if end < 0 {
				continue
			}
			switch strings.TrimSpace(key) {
			case "name":
				name = value[1 : end+1]
			case "description":
				description = value[1 : end+1]
			}
		}
		return name, description
	}
}

// readmeSummary returns the first line of prose in the README.
func readmeSummary(dir string) string {
	for _, name := range []string{"README.md", "readme.md", "Readme.md", "README"} {
		data := readFile(filepath.Join(dir, name))
		if data == "" {
			continue
		}
		inCode := false
		for line := range strings.Lines(data) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "```") {
				inCode = !inCode
				continue
			}
			// Skip headings, badges, images, HTML, tables, lists and rules.
			if inCode || line == "" || strings.ContainsRune("#!<|-=*[+", rune(line[0])) {
				continue
			}
			return strings.TrimSpace(strings.NewReplacer("**", "", "`", "", "__", "", "> ", "").Replace(line))
		}
		return ""
	}
	return ""
}

func readFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, maxFileSize))
	return string(data)
}

// Clip shortens s to at most max bytes without splitting a character.
func Clip(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	cut := max - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}
