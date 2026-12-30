package engine

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/robbespo00/portlore/internal/docker"
	"github.com/robbespo00/portlore/internal/project"
	"github.com/robbespo00/portlore/internal/scan"
	"github.com/robbespo00/portlore/internal/store"
)

// Kinds of service, from most to least interesting.
const (
	KindProject   = "project"
	KindContainer = "container"
	KindService   = "service" // databases, tools and desktop apps
	KindSystem    = "system"
)

// stacks maps program names to what people call them.
var stacks = map[string]string{
	"vite": "Vite", "next": "Next.js", "next-server": "Next.js", "nuxt": "Nuxt", "astro": "Astro",
	"webpack": "webpack", "webpack-dev-server": "webpack", "react-scripts": "Create React App",
	"ng": "Angular", "gatsby": "Gatsby", "storybook": "Storybook", "remix-serve": "Remix",
	"remix": "Remix", "svelte-kit": "SvelteKit", "parcel": "Parcel", "expo": "Expo", "wrangler": "Wrangler",
	"uvicorn": "Uvicorn", "gunicorn": "Gunicorn", "hypercorn": "Hypercorn", "flask": "Flask",
	"fastapi": "FastAPI", "manage.py": "Django", "streamlit": "Streamlit", "gradio": "Gradio",
	"jupyter": "Jupyter", "jupyter-lab": "Jupyter", "jupyter-notebook": "Jupyter", "mkdocs": "MkDocs",
	"http.server": "Python http.server", "puma": "Puma", "rails": "Rails", "hugo": "Hugo",
	"jekyll": "Jekyll", "php": "PHP", "java": "Java", "node": "Node.js", "deno": "Deno", "bun": "Bun",
	"tensorboard": "TensorBoard", "mlflow": "MLflow",
}

type tool struct{ name, description string }

// tools are well-known servers that do not belong to one project. Their data
// directory is never mistaken for a source tree.
var tools = map[string]tool{
	"postgres":        {"PostgreSQL", "Database"},
	"postmaster":      {"PostgreSQL", "Database"},
	"mysqld":          {"MySQL", "Database"},
	"mariadbd":        {"MariaDB", "Database"},
	"mongod":          {"MongoDB", "Database"},
	"redis-server":    {"Redis", "In-memory data store"},
	"valkey-server":   {"Valkey", "In-memory data store"},
	"memcached":       {"Memcached", "In-memory cache"},
	"rabbitmq-server": {"RabbitMQ", "Message broker"},
	"minio":           {"MinIO", "Object storage"},
	"qdrant":          {"Qdrant", "Vector database"},
	"weaviate":        {"Weaviate", "Vector database"},
	"ollama":          {"Ollama", "Local language models"},
	"llama-server":    {"llama.cpp", "Local language models"},
	"nginx":           {"nginx", "Web server"},
	"caddy":           {"Caddy", "Web server"},
	"httpd":           {"Apache", "Web server"},
	"tor":             {"Tor", "Anonymity network"},
	"syncthing":       {"Syncthing", "File synchronisation"},
}

var systemServices = map[string]tool{
	"ControlCenter":     {"AirPlay Receiver", "Part of macOS. Turn it off in System Settings, under AirDrop & Handoff, to free the port."},
	"rapportd":          {"Handoff", "Part of macOS. Talks to your other Apple devices."},
	"sharingd":          {"Sharing", "Part of macOS. AirDrop and shared computers."},
	"remoted":           {"Remote devices", "Part of macOS."},
	"ARDAgent":          {"Remote Management", "Part of macOS."},
	"screensharingd":    {"Screen Sharing", "Part of macOS."},
	"identityservicesd": {"Identity services", "Part of macOS. Used by iMessage and FaceTime."},
	"cupsd":             {"Printing", "The CUPS print server."},
	"sshd":              {"SSH", "Remote login."},
	"systemd-resolve":   {"DNS resolver", "Part of systemd."},
}

// appBundle finds the outermost .app in an executable path. Python and Ruby
// frameworks ship inside bundles too, but are not apps.
var appBundle = regexp.MustCompile(`/([^/]+)\.app/Contents/`)

// identify describes the process behind a listener.
func identify(l scan.Listener, home string) store.Record {
	program := scan.Program(l.Command)
	if program == "" {
		program = filepath.Base(l.Exe)
	}
	exeName := filepath.Base(l.Exe)
	r := store.Record{Dir: l.StartDir, Command: l.StartCommand, Stack: stack(program, l.Command)}

	if t, ok := firstTool(tools, strings.ToLower(program), strings.ToLower(exeName)); ok {
		r.Kind, r.Remember = KindService, true
		r.Name, r.Description = t.name, t.description
		r.Identity = "tool:" + t.name
		return r
	}
	if isSystem(l) {
		r.Kind, r.Name = KindSystem, exeName
		if t, ok := firstTool(systemServices, exeName, program); ok {
			r.Name, r.Description = t.name, t.description
		}
		r.Identity = "system:" + exeName
		return r
	}
	if inSourceTree(l.Cwd, home) {
		if p, ok := project.Detect(l.Cwd, home); ok {
			r.Kind, r.Remember = KindProject, !isTemporary(p.Root)
			r.Name, r.Description = p.Name, p.Description
			r.Identity = "project:" + p.Root + "#" + strings.ToLower(program)
			return r
		}
	}

	r.Kind, r.Name = KindService, program
	if m := appBundle.FindStringSubmatch(l.Exe); m != nil && m[1] != "Python" {
		r.Name, r.Command, r.Dir = m[1], "", ""
	}
	r.Identity = "program:" + r.Name
	if r.Dir != "" && r.Dir != "/" {
		r.Identity += "@" + r.Dir
	}
	return r
}

// stack names the framework behind a program, or at least its language.
func stack(program, command string) string {
	if name, ok := stacks[strings.ToLower(program)]; ok {
		return name
	}
	runtime, _, _ := strings.Cut(filepath.Base(strings.SplitN(command+" ", " ", 2)[0]), ".")
	switch runtime = strings.ToLower(strings.TrimRight(runtime, "0123456789")); runtime {
	case "node":
		return "Node.js"
	case "python", "ruby":
		return strings.ToUpper(runtime[:1]) + runtime[1:]
	}
	return ""
}

func identifyContainer(c docker.Container) store.Record {
	r := store.Record{Kind: KindContainer, Remember: true, Stack: c.Image}
	if c.ComposeProject == "" {
		r.Name, r.Identity = c.Name, "container:"+c.Name
		r.Command = "docker start " + c.Name
		return r
	}
	r.Name = c.ComposeProject + "/" + c.ComposeService
	r.Identity = "compose:" + c.ComposeDir + "#" + r.Name
	r.Dir = c.ComposeDir
	r.Command = "docker compose up -d " + c.ComposeService
	return r
}

func isTool(r store.Record) bool { return strings.HasPrefix(r.Identity, "tool:") }

func firstTool(table map[string]tool, names ...string) (tool, bool) {
	for _, name := range names {
		if t, ok := table[strings.TrimSuffix(name, ":")]; ok {
			return t, true
		}
	}
	return tool{}, false
}

func isSystem(l scan.Listener) bool {
	if l.User == "root" && os.Getuid() != 0 {
		return true
	}
	return hasAnyPrefix(l.Exe, "/System/", "/usr/libexec/", "/usr/sbin/", "/sbin/", "/usr/lib/systemd/")
}

// inSourceTree rules out places that hold installed software. Homebrew's own
// prefix, for one, is a git repository with a README.
func inSourceTree(dir, home string) bool {
	return dir != "" && !hasAnyPrefix(dir+"/", "/opt/homebrew/", "/usr/", "/Applications/",
		"/System/", "/Library/", "/etc/", "/proc/", home+"/Library/", home+"/.")
}

func isTemporary(dir string) bool {
	return hasAnyPrefix(dir+"/", "/tmp/", "/private/tmp/", "/var/folders/", "/private/var/folders/")
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}
