# PhoneDrive

<img src="docs/assets/icon.png" alt="PhoneDrive icon" width="96" height="96">

**Your Android phone, directly in Finder.** A small, open-source macOS menu bar app for copying files over USB. No subscription, cloud account, kernel extension, or Android companion app.

**[Download PhoneDrive for macOS](https://github.com/oiv-an/PhoneDrive/releases/latest)** · [All releases](https://github.com/oiv-an/PhoneDrive/releases)

[Русская инструкция](README.ru.md) · [Architecture](docs/ARCHITECTURE.md) · [Validation](docs/VALIDATION.md) · [Release guide](docs/RELEASING.md)

## Install

1. Open the PhoneDrive DMG and drag **PhoneDrive** into **Applications**.
2. Open PhoneDrive once. A phone icon appears in the menu bar; there is no main window or Dock icon.
3. On Android, enable **USB debugging** in Developer options, connect a USB data cable, unlock the phone, and allow this Mac.
4. Click the phone icon → **Open phone**. Copy files in Finder normally, in either direction.

The app enables **Launch at login** on first launch. Turn it off or back on in **PhoneDrive → Settings → Launch at login**. You can also manage it in macOS System Settings → General → Login Items. A choice made in macOS is respected. Disabling automatic startup does not interrupt the current session.

Before disconnecting, wait for Finder to finish copying and eject the phone drive. After manual ejection, choose **Reconnect phone** or reconnect the USB cable. Quitting PhoneDrive disconnects its drives.

**Requirements:** macOS 13 or later; Apple Silicon or Intel; an Android device supporting ADB `stat_v2`, `ls_v2`, and `shell_v2`. The USB connection must already be authorized. The full app bundles ADB; Homebrew and development tools are not required to run it.

**Signing:** current local builds are ad-hoc signed and are not notarized by Apple. A downloaded build may be blocked by Gatekeeper. Review its source and origin, then use macOS **Privacy & Security → Open Anyway** if you choose to run it, or build locally. No system-wide security changes are needed. Developer ID signing and notarization are supported by the release script; they require the maintainer's Apple credentials.

## What you can access

Shared storage: DCIM, Download, Documents, Movies, Pictures, and other folders Android permits this connection to access. Compatible removable SD storage is exposed separately when discovered.

This is **not** root access. Private app data, protected system files, other Android users' files, and storage denied by the phone remain inaccessible. MTP without USB debugging is not implemented.

## Build from source

Install Xcode Command Line Tools or Xcode, Go 1.26+, and Python 3.11+. Then, from this directory:

```sh
make test check
make dmg
```

Outputs: `build/PhoneDrive.app` and `dist/PhoneDrive-0.2.0-universal.dmg`. The builder compiles both macOS architectures and downloads the official ADB archive pinned by URL and SHA-256 in `third_party/adb.lock.json`. It includes complete dependency notices. For an offline build with installed dependencies, pass a universal ADB binary and its sibling `NOTICE.txt`:

```sh
python3 scripts/build-app.py --adb /path/to/platform-tools/adb --dmg
```

To install the source build locally, quit an older PhoneDrive app, then run `make install`. `python3 scripts/install.py --destination "$HOME/Applications/PhoneDrive.app"` supports a per-user Applications folder.

The optional CLI is built by `make build`. See `build/phonedrive status` or `build/phonedrive run --help`.

## Privacy and behavior

Files travel between this Mac and the phone. PhoneDrive's WebDAV server binds only to IPv4 loopback, uses a random private path for each volume, and rejects browser Origin requests. No telemetry or account system is included. It shares the local ADB server with other Android tools and never intentionally shuts that server down.

Local settings, private connection addresses, mount ownership records, and logs live in `~/Library/Application Support/PhoneDrive/`. Do not upload that directory, ADB keys, or raw diagnostic logs to public issues. The local connection URL is a capability secret, not a replacement for protecting your macOS user account.

Finder can create `.DS_Store` and `._*` metadata files on the phone. Deleting a file in Finder deletes it from the phone. This is a mounted drive, not a backup or synchronization tool.

Known limitations and failure recovery are documented in [Architecture](docs/ARCHITECTURE.md). In particular, macOS's silent WebDAV mode may display free space as `--`, and seeking deep into a large file is slower than sequential copying.

## Uninstall

Turn off **Launch at login**, quit PhoneDrive, and move the app to the Trash. Alternatively, after quitting, run `python3 scripts/install.py --uninstall`. The uninstaller preserves local state and never removes phone files or shared ADB keys.

**Never recursively delete the local `Volumes` directory while a phone is mounted.** Its contents are the phone's real files.

## Contributing and releases

See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md), and [docs/RELEASING.md](docs/RELEASING.md). GitHub Actions builds the universal DMG and runs tests. It does not publish releases automatically. `make source` creates a source-only archive using an explicit allowlist; local device reports, build caches, and credentials are excluded.

Original PhoneDrive code is [MIT licensed](LICENSE). ADB, Go, and `golang.org/x/net/webdav` retain their upstream licenses. See [third_party/README.md](third_party/README.md).
