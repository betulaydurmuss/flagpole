# Contributing

Issues and pull requests are welcome.

- Keep to the standard library; flagpole and its client have no
  dependencies and should stay that way.
- Run `go test -race ./...` and `golangci-lint run` before opening a pull
  request.
- Deciding lives in one place, `internal/flag`. A new operator or rule
  belongs there, with tests for matching and for validation, and in
  `docs/flags.md`.
- Never change how rollouts hash users: it would move people between
  variants of every running rollout.
- The panel is plain HTML, CSS and JavaScript under `internal/server/ui`.
  The content security policy forbids inline scripts and styles, including
  `style` attributes.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/).
