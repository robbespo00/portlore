# Architecture

portlore is one Go binary. `portlore serve` runs a loop that observes the machine and a web server that shows the result.

```mermaid
flowchart LR
  scan["scan<br>lsof, ps"] --> engine
  docker["docker<br>docker ps"] --> engine
  project["project<br>manifests, README"] --> engine
  probe["probe<br>title, icon"] --> engine
  engine <--> store["store<br>memory.json"]
  engine --> server["server<br>JSON API, dashboard"]
  engine --> cli
```

| Package | Job |
| --- | --- |
| `scan` | Turns `lsof` and `ps` output into listeners, and finds the command a person typed to start each one |
| `docker` | Maps published ports to containers |
| `project` | Finds the project a folder belongs to, and its name |
| `probe` | Reads the title, description and icon of a local page |
| `ports` | Checks whether a port can be handed out |
| `store` | Keeps the memory file |
| `engine` | Combines all of the above into a snapshot |
| `server` | Serves the snapshot and the dashboard |
| `service` | Runs portlore in the background with launchd or systemd |
| `cli` | Parses commands; uses the running dashboard, or an engine of its own |

## Decisions worth knowing

**One entry per server, not per process.** Reloaders and pre-forking servers share a socket between processes. `scan` keeps the topmost one.

**The command you typed, not the one that runs.** A process list says `node node_modules/.bin/vite`; you typed `npm run dev`. `scan` walks up the process tree through known task runners and stops at the shell.

**Identity is the project, not the port.** A record belongs to a folder and program, or to a container. That is why names and notes survive a port change. If two copies of a project run at once, each first claims the record that already had its port (`Store.Observe`).

**A port is free only if three things agree:** nobody listens on it, no remembered service calls it home, and the system lets us bind it. The last check covers processes we cannot see. It tries loopback and wildcard addresses, because macOS lets both share a port, and it binds without listening, so the firewall stays quiet.

**Scans are shared.** Requests reuse a snapshot up to two seconds old, and concurrent requests wait for the same scan.

**Upgrades restart the dashboard.** In the background portlore runs with `--managed`: it watches its own executable, and exits when another build replaces it. launchd or systemd then starts the new one. Under Homebrew it is registered by its `opt` path, because the versioned one disappears with the next upgrade.

**A JSON file, not a database.** The memory is a few hundred records at most, always read whole. It is replaced atomically, and an unreadable file is set aside rather than overwritten.
