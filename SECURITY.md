# Security

Report a problem [privately](https://github.com/RabahZeineddine/tack/security/advisories/new), not as an issue. Please leave out real tokens and messages. Only the newest version gets fixes.

## What Tack protects

- **Your sign-in.** It stays in a browser profile only Tack uses. The page makes each request; the token isn't given to the rest of the app or written to a log.
- **Where it connects.** Requests go only to a list of Teams addresses, each with the method it needs. The app itself connects to the internet for a call's sound, the check for a new version and, only if you add a Slack workspace, Slack.
- **The local server.** The interface talks to a server on 127.0.0.1, at an address with a random secret that changes at every start.
- **Slack links.** Tack takes `slack://` links only while you sign in to a Slack workspace, and then gives them back to the app that had them.
- **Updates.** Each version is signed with ed25519, and the app refuses one that isn't.
- **What is on disk.** Messages and pictures are erased when the app opens and closes. The names of your teams, chats and people stay, so that the window can open at once, and so do drafts you haven't sent. Settings and the browser profile stay, readable only by your user.

## What it can't protect

Someone who already runs programs as your user can read what you can. Tack uses Teams services that Microsoft doesn't document for this, so an organization may forbid it: ask first.
