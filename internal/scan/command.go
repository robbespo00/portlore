package scan

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	secretFlag = regexp.MustCompile(`(?i)(--?[\w-]*(?:password|passwd|secret|token|api[-_]?key|credential)[\w-]*)(=|\s+)([^\s-]\S*)`)
	secretEnv  = regexp.MustCompile(`(?i)\b(\w*(?:PASSWORD|PASSWD|SECRET|TOKEN|API_?KEY|CREDENTIAL)\w*)=(\S+)`)
	urlUser    = regexp.MustCompile(`(://[^\s:/@]*):[^\s@/]+@`)
)

// Redact masks values that look like credentials in a command line. Commands
// are shown in the dashboard and saved to disk, so this runs before both.
func Redact(command string) string {
	command = secretFlag.ReplaceAllString(command, "$1$2•••")
	command = secretEnv.ReplaceAllString(command, "$1=•••")
	return urlUser.ReplaceAllString(command, "$1:•••@")
}

// taskRunners start servers on behalf of a person.
var taskRunners = []string{
	"npm", "npx", "pnpm", "pnpx", "yarn", "bun", "bunx", "deno", "turbo", "nx",
	"uv", "uvx", "poetry", "pipenv", "pdm", "hatch", "rye",
	"make", "just", "task", "mise", "cargo", "go", "air",
	"bundle", "foreman", "overmind", "honcho", "gradle", "mvn",
}

var shells = []string{"sh", "bash", "zsh", "dash", "fish"}

// findLauncher walks up from pid to the outermost task runner, looking
// through the `sh -c` steps that runners put in between. It stops at the
// first interactive shell, editor or anything else it does not recognise.
func findLauncher(pid int, procs map[int]proc) (proc, bool) {
	var found proc
	cur := procs[pid]
	for range 32 {
		parent, ok := procs[cur.ppid]
		if !ok || parent.pid <= 1 {
			break
		}
		name := Program(parent.command)
		switch {
		case slices.Contains(taskRunners, name):
			found = parent
		case slices.Contains(shells, name) && strings.Contains(parent.command, " -c "):
		default:
			return found, found.pid != 0
		}
		cur = parent
	}
	return found, found.pid != 0
}

var interpreter = regexp.MustCompile(`(?i)^(node|nodejs|python[\d.]*|ruby[\d.]*|bash|sh)$`)

// binDir matches scripts that live in a bin directory and so are executable.
var binDir = regexp.MustCompile(`/\.?bin/`)

// scriptArg returns the script run by an interpreter command line, if any.
func scriptArg(command string) (script, rest string, ok bool) {
	head, tail := nextField(command)
	if !interpreter.MatchString(filepath.Base(head)) || tail == "" || tail[0] == '-' {
		return "", "", false
	}
	script, rest = nextField(tail)
	return script, rest, true
}

// Program returns the short name of what a command line really runs: "vite"
// for "node /app/node_modules/.bin/vite --host", "uvicorn" for
// "python -m uvicorn app:main".
func Program(command string) string {
	head, tail := nextField(command)
	if script, _, ok := scriptArg(command); ok {
		return trimScript(script)
	}
	if interpreter.MatchString(filepath.Base(head)) {
		if module, found := strings.CutPrefix(tail, "-m "); found {
			name, _ := nextField(module)
			return name
		}
	}
	return strings.TrimPrefix(filepath.Base(head), "-") // login shells are "-zsh"
}

func trimScript(path string) string {
	base := filepath.Base(path)
	// Entry points such as vite/bin/vite.js, npm/bin/npm-cli.js.
	base = strings.TrimSuffix(base, "-cli.js")
	if strings.Contains(path, "/bin/") {
		base = strings.TrimSuffix(strings.TrimSuffix(base, ".js"), ".mjs")
	}
	return base
}

// TidyCommand rewrites a raw command line into something worth copying: the
// interpreter in front of an executable script is dropped, and paths inside
// dir become relative to it.
func TidyCommand(command, dir string) string {
	if script, rest, ok := scriptArg(command); ok && binDir.MatchString(script) {
		if slices.Contains(taskRunners, trimScript(script)) {
			script = trimScript(script)
		}
		command = strings.TrimSpace(script + " " + rest)
	}
	if dir != "" && dir != "/" {
		command = strings.ReplaceAll(" "+command, " "+strings.TrimSuffix(dir, "/")+"/", " ./")[1:]
	}
	return command
}
