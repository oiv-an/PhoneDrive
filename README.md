# PhoneDrive

<img src="docs/assets/icon.png" alt="PhoneDrive icon" width="96" height="96">

**Your Android phone, directly in Finder.** A small macOS menu bar app for copying files over USB, with live transfer progress. No subscription, cloud account, kernel extension, or Android companion app.

**Free for personal and noncommercial use.** For commercial use, contact the author. See [License](#license).

**[Download PhoneDrive for macOS](https://github.com/oiv-an/PhoneDrive/releases/latest)** · [All releases](https://github.com/oiv-an/PhoneDrive/releases)

[Русская инструкция](README.ru.md) · [Architecture](docs/ARCHITECTURE.md) · [Validation](docs/VALIDATION.md) · [Release guide](docs/RELEASING.md)

## What it does

- **Phone as a Finder drive.** Copy, move, rename, and delete files and folders in both directions with ordinary Finder commands.
- **Transfer progress.** A small panel shows the file being copied, direction, size, speed, and remaining time, then a summary of the batch. The menu bar icon shows the percentage.
- **"Android connected" panel.** Appears when a phone is mounted, with an **Open folder** button.
- **One click to open.** Clicking the menu bar icon opens the phone in Finder. Right click or Control-click shows the menu.
- **Automatic updates.** The GitHub build checks for new releases, shows what changed, and updates and restarts itself. It never interrupts a running transfer.
- **Launch at login**, bundled ADB, Apple Silicon and Intel.

## Install

1. Open the PhoneDrive DMG and drag **PhoneDrive** into **Applications**.
2. Open PhoneDrive once. A phone icon appears in the menu bar; there is no main window or Dock icon.
3. On Android, enable **USB debugging** in Developer options, connect a USB data cable, unlock the phone, and allow this Mac.
4. Click the phone icon. Copy files in Finder normally, in either direction.

The app enables **Launch at login** on first launch. Turn it off or back on in **PhoneDrive → Settings → Launch at login**, or in macOS System Settings → General → Login Items. A choice made in macOS is respected. Disabling automatic startup does not interrupt the current session.

Before disconnecting, wait for copying to finish and eject the phone drive. After manual ejection, choose **Reconnect phone** or reconnect the USB cable. Quitting PhoneDrive disconnects its drives.

**Requirements:** macOS 13 or later; Apple Silicon or Intel; an Android device supporting ADB `stat_v2`, `ls_v2`, and `shell_v2`, with USB debugging authorized for this Mac.

**Signing:** release builds are signed with the publisher's Apple Developer ID and notarized by Apple. Builds made from source are ad-hoc signed and do not receive automatic updates signed by someone else: the updater accepts only archives signed by the publisher.

## Updates

| Edition        | Where                                                            | Updates                                                                    |
| -------------- | ---------------------------------------------------------------- | -------------------------------------------------------------------------- |
| GitHub release | [Releases](https://github.com/oiv-an/PhoneDrive/releases/latest) | Built-in: **Check for Updates…** in the menu, and automatically once a day |
| Mac App Store  | planned                                                          | Through the App Store                                                      |

## What you can access

Shared storage: DCIM, Download, Documents, Movies, Pictures, and other folders Android permits this connection to access. Compatible removable SD storage is exposed separately when discovered.

This is **not** root access. Private app data, protected system files, other Android users' files, and storage denied by the phone remain inaccessible. MTP without USB debugging is not implemented.

## Privacy and behavior

Files travel only between this Mac and the phone. PhoneDrive's WebDAV server binds only to IPv4 loopback, uses a random private path for each volume, and rejects browser Origin requests. No telemetry or account system is included. The only network request the app makes is the update check to the GitHub API. It shares the local ADB server with other Android tools and never intentionally shuts that server down. See the [privacy policy](docs/PRIVACY.md).

Local settings, private connection addresses, mount ownership records, transfer status, and logs live in `~/Library/Application Support/PhoneDrive/`. Do not upload that directory, ADB keys, or raw diagnostic logs to public issues. The local connection URL is a capability secret, not a replacement for protecting your macOS user account.

Finder can create `.DS_Store` and `._*` metadata files on the phone. Deleting a file in Finder deletes it from the phone. This is a mounted drive, not a backup or synchronization tool.

Known limitations and failure recovery are documented in [Architecture](docs/ARCHITECTURE.md). In particular, macOS's silent WebDAV mode may display free space as `--`, and seeking deep into a large file is slower than sequential copying.

<details>
<summary><b>Build from source</b></summary>

Install Xcode Command Line Tools or Xcode, Go 1.26+, and Python 3.11+. Then, from this directory:

```sh
make test check
make dmg
```

Outputs: `build/PhoneDrive.app`, `dist/PhoneDrive-<version>-universal.dmg`, and `dist/PhoneDrive-<version>-universal.zip` (the archive the updater downloads). The builder compiles both macOS architectures and downloads the official ADB archive pinned by URL and SHA-256 in `third_party/adb.lock.json`. It includes complete dependency notices. For an offline build with installed dependencies, pass a universal ADB binary and its sibling `NOTICE.txt`:

```sh
python3 scripts/build-app.py --adb /path/to/platform-tools/adb --dmg
```

To install the source build locally, quit an older PhoneDrive app, then run `make install`. `python3 scripts/install.py --destination "$HOME/Applications/PhoneDrive.app"` supports a per-user Applications folder.

The optional CLI is built by `make build`. See `build/phonedrive status` or `build/phonedrive run --help`.

</details>

<details>
<summary><b>Uninstall</b></summary>

Turn off **Launch at login**, quit PhoneDrive, and move the app to the Trash. Alternatively, after quitting, run `python3 scripts/install.py --uninstall`. The uninstaller preserves local state and never removes phone files or shared ADB keys.

**Never recursively delete the local `Volumes` directory while a phone is mounted.** Its contents are the phone's real files.

</details>

## License

PhoneDrive 0.3.0 and later are source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE):

- **Personal and noncommercial use is free.** Download a release or build from source.
- **Commercial use** (in a company or for paid work) requires a commercial license from the author: open an issue or reach the author through the [Telegram channel](https://t.me/olyanskiy_tech).

PhoneDrive 0.2.0 and earlier remain under the MIT License. ADB, Go, and `golang.org/x/net/webdav` retain their upstream licenses; see [third_party/README.md](third_party/README.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md), and [docs/RELEASING.md](docs/RELEASING.md). GitHub Actions builds the universal DMG and runs tests; it does not publish releases. `make source` creates a source-only archive using an explicit allowlist; local device reports, build caches, and credentials are excluded.

Author: Ivan Olyanskiy · [Telegram channel](https://t.me/olyanskiy_tech)
