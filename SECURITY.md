# Security

Report a problem [privately](https://github.com/tackdesktop/tack/security/advisories/new), not as an issue. Please leave out real tokens and messages. Only the newest version gets fixes.

## What Tack protects

- **Your sign-in.** It stays in a browser profile only Tack uses. The page makes each request; the token isn't given to the rest of the app or written to a log.
- **Where it connects.** Requests go only to a list of Teams addresses, each with the method it needs. The app itself connects to the internet for a call's sound, a picture, video or document that somebody attached (from the SharePoint it is in, yours or of another organization that shares with you, at an address SharePoint gives for about an hour, which works without the sign-in and stays in memory; its miniature comes from Microsoft's service for those, `svc.ms`), the check for a new version, an interface language that doesn't come with it, when you choose one (a public file of Slack's) and, only if you add a Slack workspace, Slack.
- **Links you write.** For a link's preview, its address goes to Teams' own preview service, already while you write, as in Teams. The site sees that service and not you. Addresses in numbers, names that only your network has (`.local`, `.internal`, `.corp` and the like), and those of Teams and SharePoint don't go. An internal site with a public name does go: Tack can't tell it from any other. Nor do links in the conversation with Claude, which is only in Tack.
- **The local server.** The interface talks to a server on 127.0.0.1, at an address with a random secret, and every request carries a second one. Both change at every start, and the app never hands the address to a browser or the clipboard.
- **Slack links.** Tack takes `slack://` links only while you sign in to a Slack workspace, and then gives them back to the app that had them.
- **Updates.** Each version is signed with ed25519, and the app refuses one that isn't. From 0.7.19 on it knows two keys: the next versions are signed with one that no program on the maintainer's computer reads without a click.
- **Calls.** Captions are made on your computer by the system's own transcription: the sound goes nowhere. The transcript is kept encrypted until you delete it. Whether you may transcribe a call is up to your law and your organization: tell the others.
- **Claude and other agents.** Off until you turn them on. Claude runs as your own Claude Code, so what it reads to answer you goes to your account there. It can read and propose; only you send. If you let it use other MCP servers of yours, it asks before each use and shows all it would send, because a message it reads may try to steer it. The server for other agents listens on 127.0.0.1 and asks for a token.
- **What is on disk.** Recent messages are kept encrypted, with the key in the system's keychain; Preferences turns that off or deletes them. Pictures are erased when the app opens and closes. The names of your teams, chats and people stay, so that the window can open at once, and so do drafts you haven't sent. Settings and the browser profile stay, readable only by your user. Signing out of Teams deletes all of it.

## What it can't protect

Someone who already runs programs as your user can read what you can. Tack uses Teams services that Microsoft doesn't document for this, so an organization may forbid it: ask first.
