# Tack on Linux

It builds, its window opens and it starts the browser for the sign-in: CI checks that on every push, on Ubuntu. Nobody has used it with a Teams account there yet, so there is no download. If you try it, [tell us how it went](https://github.com/tackdesktop/tack/issues).

## Build it

You need Go (the version in `go.mod`), and Chrome, Edge, Chromium or Brave for the sign-in. On Ubuntu or Debian:

```bash
sudo apt install gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-x11-dev libgles2-mesa-dev libegl1-mesa-dev libffi-dev libxcursor-dev libvulkan-dev
packaging/linux/build-tack.sh
dist/Tack-0.0.0-linux-amd64/tack
```

`tack --demo` opens it with a made-up company, without signing in.

## What is missing

- Updates: build it again.
- The copy of your messages kept on disk between launches: its key lives in the macOS keychain.
- Live captions of calls, which use macOS's transcriber.
- Installing it: `tack.desktop` and `tack.png` are in the folder, to be put where your desktop looks for them.
