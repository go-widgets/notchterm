# notchterm

A Quake-style drop-down terminal tied to the MacBook notch. A global hot key
slides a panel down from under the notch, a login shell runs in it, and the
same key slides it away again.

It is pure Go: no cgo, no Objective-C source. The terminal emulation is
[go-widgets/vt](https://github.com/go-widgets/vt) (bytes in, cells out), the
window and menu-bar pieces are AppKit reached through purego and
[go-macos](https://github.com/go-macos), and the shell runs on a pty.

## Install

Download `Notchterm-<version>-arm64.dmg` (Apple silicon) or
`Notchterm-<version>-amd64.dmg` (Intel) from the
[latest release](https://github.com/go-widgets/notchterm/releases/latest),
open it and drag `Notchterm` onto `Applications`. A `.sha256` file sits beside
each image.

### Gatekeeper

The app is signed **ad hoc**: there is no Apple Developer ID and no
notarization, by decision. macOS therefore warns that it cannot check the app
for malware. Compare the image with its `.sha256` first. Then open
`Notchterm` once (it is refused), go to **System Settings > Privacy &
Security**, scroll to the Security section and choose **Open Anyway** (on
macOS 14 and earlier, right-click the app and choose **Open** works too). From
the command line,
`xattr -dr com.apple.quarantine /Applications/Notchterm.app` does the same.

There is no `.pkg` installer yet: it waits for the first release of
[go-macos/apppkg](https://github.com/go-macos/apppkg).

## Use

Press `ctrl+grave` (the key above Tab on a US keyboard). Type in the shell as
usual; press the key again to hide the panel.

From a checkout, or with `go install github.com/go-widgets/notchterm/cmd/notchterm@latest`:

    notchterm [flags]
    notchterm version

| flag | meaning | default |
| --- | --- | --- |
| `--hotkey` | global hot key that toggles the terminal | `ctrl+grave` |
| `--width` | panel width, fraction of the screen, (0..1] | `0.6` |
| `--height` | panel height, fraction of the screen, (0..1] | `0.4` |
| `--shell` | shell to run | `$SHELL`, as a login shell |
| `--font` | font name | system monospaced |
| `--font-size` | font size in points | `13` |
| `--no-ear` | do not put the terminal icon on the notch | off |
| `--no-motion` | do not animate the panel | off |

## Build

    go build ./cmd/notchterm
    go test ./...

macOS only at run time; the core (session, key translation, spans) is
portable and tested everywhere. `FuzzStream` and `FuzzKeys` fuzz the input and
parse path, with a committed corpus under `testdata/fuzz`.

## Releasing

A published release triggers `.github/workflows/release.yml`, which builds one
`.dmg` per architecture with `internal/release/mkdmg` (the bundle is sealed
ad hoc with `codesign`, hence a macOS runner) and attaches them with their
checksums.
