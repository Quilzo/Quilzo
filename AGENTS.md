# Notes for coding agents

What an agent working in this repository needs before its first change. A
person should read [CONTRIBUTING.md](CONTRIBUTING.md); this file is the part
of it, and of the tests, that a patch is most often returned for.

Quilzo is a program for Windows, for one person on their own computer: a small
window (`cmd/quilzo-pc`), and beside it the engine that web apps are made with
(`cmd/quilzo`). The engine can do much more than the window shows. A new thing
for the person goes into the window and into `docs/manual.md`; it does not need
a server, an account or a second person to be useful.

## Build and check

```bash
go build -o quilzo ./cmd/quilzo
go run cmd/gofmt -l .        # must print nothing
go vet ./...                 # must print nothing
go test ./...                # the whole suite
GOOS=windows go build -ldflags "-H windowsgui" -o Quilzo.exe ./cmd/quilzo-pc
```

`go run cmd/gofmt` is the toolchain's own gofmt, the one CI uses. An older
`gofmt` on the PATH can call a file clean that CI rejects.

`./cmd/quilzo` holds most of the tests and takes many minutes. While working,
run what the change touches, `go test -run 'TestName' ./cmd/quilzo`, and
the whole suite before a pull request.

## Rules the tests enforce

- **Standard library only.** `go.mod` has no `require` block and a test fails
  if one appears. Write the part that is needed instead of importing it.
  Code that must use a third-party library lives in a module of its own with
  its own `go.mod`, outside the build of the binary.
- **Every capability on every surface, or a written reason.** A module
  registers itself on four: the command line (`registerCLI` in
  `cmd/quilzo/modules.go`), the admin (`registerScreens` in
  `internal/admin/modules.go`), the HTTP API (`registerRoutes` in
  `internal/api/modules.go`, with an example in a test file through
  `moduleExamples`) and MCP (its `ops`). One it should not have is declared
  with `register.Without` and a reason. The tests walk the source and fail on
  a capability that is in one and missing from another.
- **`--json` answers an object.** A module's command answers one JSON
  object, never a bare list, so a field can be added without breaking a
  reader.
- **A setting is never weaker by default.** A setting in
  `internal/config/settings.go` with a `Weaker` function must not call its
  own default weaker.
- **Licence header.** Every `.go`, `.py` and `.mjs` file starts with the two
  SPDX lines the others have.
- **Documents state nothing that goes stale.** No version numbers in the
  install steps and no counts that change with the code. A fact about the world
  outside the tree (a release exists, a standard says something) goes in
  `docs/claims.json` with the date it was checked and the words each
  document uses for it.
- **What a document names is there.** Tests read every document for commands,
  options, settings, files and links, and hold the reference's tables of screens
  to the menu. A new command or screen gets its line in `docs/cms.md` in the
  same change.
- **Actions are pinned.** A workflow step uses an action by full commit SHA,
  with the version in a comment.

## How changes are written

- **Refuse rather than warn.** When something is wrong the program stops and
  says what to do; an override is explicit and recorded in the audit log.
- **Comments say why.** The reasoning, the alternative rejected, the bug that
  made the shape necessary. Not what the next line does.
- **Plain words** in messages, help and documents: what happened and what to
  do next, without jargon where a plain word will do.
- **Sign off every commit** (`git commit -s`): the Developer Certificate of
  Origin.

## Where things are

| Path | What |
|---|---|
| `cmd/quilzo-pc` | The program with the window, for Windows |
| `internal/desk` | The talk in the window: what is understood, what is answered, what is drawn |
| `internal/tidy` | Putting a folder in order, and putting it back |
| `internal/window`, `internal/winshell` | The window itself; the Start menu, notices and the evening's time |
| `internal/finished`, `internal/cloudput` | The files that go online, read once more, and how they are sent |
| `cmd/quilzo` | The engine: the command line, `quilzo serve` and the wiring between packages |
| `internal/agent` | Agent declarations, runs, the gate every action passes |
| `internal/admin` | The admin: server-rendered screens, no JavaScript build |
| `internal/api` | The HTTP API under `/api/v1` and its OpenAPI description |
| `internal/mcp` | The agent interface (MCP), over stdio and HTTP |
| `internal/audit` | The hash-chained, signed audit log and its proofs |
| `internal/register` | The security record's kinds and the surfaces ledger |
| `internal/config` | Every setting, with why it exists and what it controls |
| `docs/manual.md` | The guide for the person who uses Quilzo, one task at a time |
| `docs/cms.md` | The engine's reference, for people who build on it |
