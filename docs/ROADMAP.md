# Roadmap

The goal: do the day's work without opening Teams, in an app as quick and familiar as Slack. [FEATURES.md](FEATURES.md) says what works today.

## Now

- **Slack and Teams side by side.** Clack, which Tack is built on, is already a full Slack client. What is missing is Teams as one more workspace in the switcher, and the network lock applied to each account instead of the whole app.
- **Notifications you can trust.** With the window closed, and following what is muted in Teams.
- **Trying against real Teams** what only has tests so far (🧪 in the list).

## Next

- **Channels:** create, join, leave, rename; a new one shows up by itself.
- **Permissions:** hide what you may not do, instead of refusing it afterwards.
- **Calls:** camera and screen inside the app.
- **Profile:** manager, phone, organization chart.

## Later

- Calendar, with the day's meetings.
- Windows, then Linux.
- Scheduled messages, custom emoji, app buttons that answer.
- An assistant and MCP tools. Off by default, and last on purpose.

## Not planned

- A server of ours in the middle: Tack talks straight to Teams.
- Getting around what an organization doesn't allow.

## Rules for every feature

1. An action that Teams refused never looks as if it worked.
2. It costs nothing while idle: the target is under 1% of the processor and 300 MB for the app itself.
3. It has a test with made-up data.
