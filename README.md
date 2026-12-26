<div align="center"><img src="assets/tackicon/tack-512.png" width="96" alt=""><h1>Tack</h1></div>

**English** · [Português](README.pt-BR.md)

Microsoft Teams in a fast native app that feels like Slack. Written in Go, built on [Clack](https://github.com/some-du6e/clack).

<picture><source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/tack-dark.png"><img src="docs/screenshots/tack-light.png" alt="Tack showing a made-up company"></picture>

> Unofficial. Not affiliated with Microsoft, Slack or Salesforce, whose trademarks are theirs. Tack uses the same internal services Teams web uses, with your own account; Microsoft doesn't support that and can change them at any time. On a work account, ask your IT or security team first.

## What works

Channels, chats, threads, reactions, search, images and files, app cards, presence, unread marks, notifications and voice calls inside the app. Your calendar, with meetings that open in a Teams web window. Your real Slack workspaces can sit next to Teams, in the same app. [The full list, and what is missing](docs/FEATURES.md) · [Roadmap](docs/ROADMAP.md).

## Install

On a Mac, with Chrome, Edge or Brave ([more on the site](https://rabahzeineddine.github.io/tack/)):

```bash
curl -fsSL https://github.com/RabahZeineddine/tack/releases/latest/download/install.sh | bash
```

It goes to `~/Applications` and updates itself. To build it instead, with Go:

```bash
packaging/macos/build-tack.sh 0.0.0
open dist/arm64/Tack.app            # dist/amd64 on an Intel Mac
```

To look around in a made-up company, with no account and no connection:

```bash
go run ./cmd/clack teams --demo
```

## Your data

You sign in on Microsoft's own page, in a browser profile only Tack uses. The token stays in that browser: Tack asks the page to make each request. There is no server of ours in the middle. Tack asks once whether it may report crashes and start times to its makers, never messages, names or links; until you say yes, it sends nothing. The last 100 messages of conversations you opened in the past 30 days stay on your computer so they open at once, encrypted with a key in the macOS Keychain; Preferences, Advanced turns this off and deletes them. Every other cache is erased when the app opens and closes; names and your unsent drafts stay. [How it works](docs/TEAMS.md) (Portuguese).

## Contributing

Bugs, ideas and pull requests are welcome, in English or Portuguese: start with [CONTRIBUTING.md](CONTRIBUTING.md). Security problems go through [SECURITY.md](SECURITY.md).

## Credits

[Clack](https://github.com/some-du6e/clack) (MIT) is the interface and most of this code; [its README](docs/clack/README.md) is kept here. [Rusty Teams](https://github.com/danieldaeschle/rusty-teams) (MIT) showed how Teams' services work. Everything else is in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). MIT license.
