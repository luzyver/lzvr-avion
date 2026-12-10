# Contributing to Avion

Thanks for helping. Bug reports, fixes, and focused improvements are welcome.

## Before you start

For anything larger than a small fix, open an issue first so the approach can be agreed before you write code. `PRODUCT.md` lists what is planned and the constraints Avion keeps, such as running on a 1 GB VPS without root privileges.

## Development setup

You need Go (see `go.mod`) and Node.js 24 or later.

```sh
cd web && npm ci && npm run build && cd ..
go run ./cmd/avion -demo
```

Demo mode serves sample data at http://127.0.0.1:8971 without a database or mail server. For frontend work, run `npm run dev` in `web/` alongside it. Vite forwards `/api` to the demo server.

## Checks

Run these before opening a pull request. CI runs the same ones.

```sh
cd web && npm run check && npm run build && cd ..
go vet ./...
go test ./...
```

## Pull requests

- Keep each pull request to one change, and add or update tests for behavior you change.
- Write commit messages in the [Conventional Commits](https://www.conventionalcommits.org/) format, for example `fix(webmail): Keep the selection after a refresh`.
- Follow `DESIGN.md` for interface changes and keep the interface text in English.
- Update `deploy/README.md` when installation, configuration, or upgrade steps change.

Report security problems privately as described in [SECURITY.md](SECURITY.md), not in an issue.
