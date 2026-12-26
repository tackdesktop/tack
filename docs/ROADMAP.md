# Roadmap

The goal: do the day's work without opening Teams, in an app as quick and familiar as Slack. [FEATURES.md](FEATURES.md) says what works today.

## Now

- **Slack and Teams side by side.** Written: add a Slack workspace from the switcher. Needs use with real accounts, and one list of unread messages for both.
- **Notifications you can trust.** Through macOS itself, checked on Macs other than the maintainer's.
- **Trying against real Teams** what only has tests so far (🧪 in the list).

## Next

- **Channels:** add people to a team, and see who moderates.
- **Calls:** camera and screen in groups, and a notice of every missed call.
- **More of macOS:** Quick Look for attachments, sharing to Tack from other apps.

## Later

- Calendar: create and move a meeting.
- Windows, then Linux.
- App cards: parts that open (Action.ShowCard), ratings, and app forms that are web pages.
- An assistant and MCP tools. Off by default, and last on purpose.

## Not planned

- A server of ours in the middle: Tack talks straight to Teams.
- Getting around what an organization doesn't allow.

## Rules for every feature

1. An action that Teams refused never looks as if it worked.
2. It costs nothing while idle: the target is under 1% of the processor and 300 MB for the app itself.
3. It has a test with made-up data.
