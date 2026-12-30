# Contributing

Thanks for helping. For anything bigger than a small fix, open an issue first so we can agree on the approach.

## Run it

You need Go 1.25 or later, `lsof`, and Node 22 or later for the dashboard's tests.

```sh
make run     # dashboard on http://localhost:7118, with its own memory file
make check   # formatting, vet and all tests, as in CI
```

`make run` uses another port and memory file so it does not disturb an installed portlore. The web files are embedded in the binary: restart it after changing them.

## Common changes

- **Recognise a framework:** add its program name to `stacks` in `internal/engine/identify.go`.
- **Recognise a database or tool:** add it to `tools` in the same file.
- **Add a color theme:** define its nine colors in `app.css` and list its name in `theme.js`, both in `internal/server/web`.
- **Read another project manifest:** add it to `manifests` in `internal/project/project.go`, with a case in the test.

## Ground rules

- No third-party Go modules, and no build step for the web page. Both keep portlore easy to audit, which matters for something that reads your process list.
- portlore only observes. Features that stop or start processes are out of scope for now.
- Page titles, icons and commands come from other programs. Insert them as text, never as HTML.
- New behaviour comes with a test. Parsers are tested on captured output, so please include a sample from your system.
