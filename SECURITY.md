# Security

Report a problem [privately](https://github.com/tackdesktop/tack/security/advisories/new), not as an issue. Please leave out real tokens and messages. Only the newest version gets fixes.

## What Tack protects

- **Your sign-in.** It stays in a browser profile only Tack uses. The page makes each request; the token isn't given to the rest of the app or written to a log.
- **Where it connects.** Requests go only to a list of Teams addresses, each with the method it needs. The app itself connects to the internet for a call's sound, the check for a new version, an interface language when you choose one (a public file of Slack's) and, only if you add a Slack workspace, Slack.
- **The local server.** The interface talks to a server on 127.0.0.1, at an address with a random secret, and every request carries a second one. Both change at every start, and the app never hands the address to a browser or the clipboard.
- **Slack links.** Tack takes `slack://` links only while you sign in to a Slack workspace, and then gives them back to the app that had them.
- **Updates.** Each version is signed with ed25519, and the app refuses one that isn't.
- **What is on disk.** Recent messages are kept encrypted, with the key in the system's keychain; Preferences turns that off or deletes them. Pictures are erased when the app opens and closes. The names of your teams, chats and people stay, so that the window can open at once, and so do drafts you haven't sent. Settings and the browser profile stay, readable only by your user. Signing out of Teams deletes all of it.

## What it can't protect

Someone who already runs programs as your user can read what you can. Tack uses Teams services that Microsoft doesn't document for this, so an organization may forbid it: ask first.
