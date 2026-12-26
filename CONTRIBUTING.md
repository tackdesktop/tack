# Contributing to Tack

Issues and pull requests are welcome, in English or Portuguese. For anything large, open an issue first. [FEATURES.md](docs/FEATURES.md) and the [roadmap](docs/ROADMAP.md) show where help is useful: trying a 🧪 feature on a real account and saying what happened is already a contribution.

## Never put real data here

No real names, messages, tenant ids, tokens, internal addresses or screenshots of a real account: not in code, tests, issues or logs. Use the made-up company (`internal/teams/fixture.go`) and `*.example` addresses. `clack teams --demo` is the place for screenshots.

## Where things are

| Path | What it is |
|---|---|
| `internal/teams` | the bridge to Teams: reading, writing, realtime, calls |
| `internal/demo`, `internal/fakeslack` | the local Slack-shaped server the interface talks to |
| `internal/huddle/line.go` | a call's sound |
| `cmd/clack/teams.go` | the app's start |
| the rest | Clack; fixes that aren't about Teams belong [there](https://github.com/some-du6e/clack) too |

## Rules the bridge keeps

- The sign-in token never leaves the browser page.
- Every address it may ask for is listed (`allowed`, `allowedWrite`, `allowedMedia`, `allowedCall`). A new one needs a test.
- A write is never repeated on its own: a message whose answer was lost may have arrived.
- Copy no code from projects under licenses incompatible with MIT (AGPL, for one).

## Before a pull request

```bash
gofmt -l cmd internal packaging
go vet ./internal/teams ./internal/demo ./cmd/clack
go test ./internal/teams ./internal/demo ./internal/fakeslack ./internal/desktop ./internal/huddle ./cmd/clack
```
