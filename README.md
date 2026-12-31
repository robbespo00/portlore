# portlore

**A home page for your localhost.** See what runs on which port, open it with a click, and find out which project usually lives there when nothing does.

[![CI](https://github.com/robbespo00/portlore/actions/workflows/ci.yml/badge.svg)](https://github.com/robbespo00/portlore/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-f5c431)](LICENSE)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshot-dark.png">
  <img alt="The portlore dashboard, laid out like a terminal app: running and sleeping projects on the left, details of the selected one and free ports on the right." src="docs/screenshot-light.png">
</picture>

If you work on several projects, you know the questions. What is on 8000? Can I use 3001? How did I start that thing last month?

- **Names, not numbers.** Each port shows the project name, the page's own title, description and icon, its folder and its framework.
- **Memory.** portlore remembers a project after you stop it: its usual port, and the command that started it, ready to copy.
- **Free ports you can trust.** `portlore free 8000` skips ports in use *and* ports that belong to a project that is off right now.
- **Your own words.** Rename a service or leave a note. Both follow the project if its port changes.
- **Containers too.** Published Docker ports show the container or Compose service, not `com.docker.backend`.

**Keyboard first.** Arrows or `j` `k` to move, `enter` to open, `/` to search, `n` for a note, `c` for the start command, `f` for a free port. `t` changes the colors: pick one of four themes, or choose your own background and highlight.

It is a single binary with no dependencies beyond `lsof` and `ps`, there is nothing to configure, and nothing leaves your computer.

## Install

With [Homebrew](https://brew.sh), on macOS or Linux:

```sh
brew install robbespo00/tap/portlore
portlore start
```

The dashboard is now at <http://localhost:7117>, and comes back at every login. After `brew upgrade` it restarts by itself.

```sh
portlore status   # is it running, and which version?
portlore stop     # stop it, and do not start it at login
```

<details>
<summary>Without Homebrew</summary>

Download an archive from the [releases](https://github.com/robbespo00/portlore/releases), or build it with Go 1.25 or later:

```sh
go install github.com/robbespo00/portlore/cmd/portlore@latest
```

If your shell cannot find `portlore`, add `$(go env GOPATH)/bin` to your `PATH`.

</details>

### As an app on your Mac

Open the dashboard in Safari and choose **File > Add to Dock**, or in Chrome **Cast, Save and Share > Install portlore**. portlore then has its own icon and window.

## In the terminal

```console
$ portlore ls
PORT   STATE        NAME          STACK     FOLDER
3000   running      atlas-notes   Vite      ~/dev/atlas-notes
8000   running      invoice-api   Uvicorn   ~/dev/invoice-api
5173   asleep 2d    tide-tables   Vite      ~/dev/tide-tables

$ portlore which 5173
5173 is not in use, but tide-tables usually runs there
  folder        ~/dev/tide-tables
  started with  npm run dev

$ portlore open atlas
$ PORT=$(portlore free 8000) npm run dev
```

`portlore help` lists every command, and `portlore help free` explains one. `portlore ls --json` prints the same data for scripts. These commands ask the dashboard if it is running, and scan by themselves if it is not.

## From your phone or another computer

By default only your own computer can open the dashboard. To reach it over a private network such as Tailscale, listen on that address as well:

```sh
portlore start --listen 100.101.102.103 --allow-host my-mac.tailnet-name.ts.net
```

There is no password, so anyone on that network can see your project names, folders and start commands, and edit your notes. Do not expose it to a network you do not trust. Services that listen only on localhost are listed, but another device cannot open them.

## What it does on your computer

- It runs `lsof` and `ps` every 10 seconds, or every 3 while you are looking at the dashboard, and `docker ps` if Docker is there.
- It requests `/` and the favicon from each local server when it first appears, and every 10 minutes after that. You will see these requests in your dev server's log, with the user agent `portlore`. Well-known database ports are left alone.
- It reads the manifest (`package.json`, `pyproject.toml`...) and README of projects that have a server running.
- It writes one file, `memory.json`, in `~/Library/Application Support/portlore` on macOS or `~/.config/portlore` on Linux. Set `PORTLORE_MEMORY` to move it. Projects you have not run for 90 days are dropped, unless you named them or left a note.

Start commands are saved in that file. Values that look like passwords, tokens or keys are masked first, but that is a best effort: prefer environment variables for secrets.

portlore never stops or starts your processes.

## Limits

- Processes that belong to other users, root included, are not visible on macOS without `sudo`. Their ports are still reported as taken.
- A start command is rebuilt from the process list, so quotes around arguments are lost.
- Windows is not supported.

## Contributing

Bug reports and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the project, and [docs/architecture.md](docs/architecture.md) how it fits together. A framework portlore does not recognise is a good first contribution: it is usually one line.

## License

[MIT](LICENSE). The embedded [JetBrains Mono](https://github.com/JetBrains/JetBrainsMono) font is under the [SIL Open Font License](internal/server/web/fonts/OFL.txt).
