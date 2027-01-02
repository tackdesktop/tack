# Roadmap

The goal: do the day's work without opening Teams, in an app as quick and familiar as Slack. [FEATURES.md](FEATURES.md) says what works today.

## Now

- **Slack and Teams side by side.** Both stay connected. Needs more use with real accounts.
- **Notifications you can trust.** Through macOS itself, checked on Macs other than the maintainer's.
- **Trying against real Teams** what only has tests so far (🧪 in the list).
- **Help in huddles.** Captions, the transcript and Claude: they need trying in huddles between people, and in groups.

## Next

- **Huddles:** camera and screen in groups, and meetings inside the app (off until turned on), are written and need trying between people. Then: meetings of people outside your conversations.
- **Screen readers.** VoiceOver reads the window on the Mac from 0.9.31 on. It needs trying by people who use it, and then: scrolling a list from the reader, choosing which parts of a message it says, and Linux.

## Later

- The Mac's own web view in place of a hidden Chrome: less memory, and no other browser needed. It depends on what each organization's sign-in accepts.
- Opening with only Slack workspaces, without a Teams account.
- Switching to an organization where you are a guest: it needs somebody who has one to try it.
- Linux: a download, once somebody [uses it](LINUX.md) with a Teams account. Then Windows.
- Meetings: starting a recording, and polls.
- App cards: app forms that are web pages.
- Agents: tools to make files, and other work that runs on a schedule than the brief of the day.

## Not planned

- A server of ours in the middle: Tack talks straight to Teams.
- Getting around what an organization doesn't allow.

## Rules for every feature

1. An action that Teams refused never looks as if it worked.
2. It costs nothing while idle: the target is under 1% of the processor and 300 MB for the app itself.
3. It has a test with made-up data.
