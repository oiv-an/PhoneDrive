# Changelog

## Unreleased

- Mac App Store variant: `python3 scripts/build-app.py --appstore` builds a sandboxed app in `build/appstore/` without the GitHub updater. The app mounts the phone through NetFS into its own container; the backend runs with `--external-mount`.
- Mount ownership checks accept the mount source that macOS reports truncated for long URLs.
- Privacy policy added: `docs/PRIVACY.md`.

## 0.3.0 — 2026-12-24

- Transfer progress: a floating panel shows the file being copied, direction, bytes, speed, remaining time, and a summary when the batch finishes.
- The menu bar icon switches to a transfer symbol with a percentage while files are copied; the menu lists active transfers and the batch total.
- "Android connected" panel with an Open folder button when a phone is mounted.
- Clicking the menu bar icon opens the phone in Finder when one phone volume is mounted; right click or Control-click shows the menu.
- Automatic updates from GitHub Releases: release notes window, download, signature check against the publisher's Developer ID team, in-place replacement and restart. Never starts while files are being copied.
- The build produces a `PhoneDrive-<version>-universal.zip` update archive next to the DMG.
- Release builds are signed with the publisher Developer ID.
- Link to the author's Telegram channel in the menu and the About panel.
- License changed from MIT to PolyForm Noncommercial 1.0.0: free for personal and noncommercial use; commercial use requires a license from the author. Versions up to 0.2.0 remain MIT.

## 0.2.0 — 2026-09-13

- Native menu bar application with no main window or Dock icon.
- Launch at login enabled on first launch, with a persistent menu toggle and macOS Login Items integration.
- Universal Apple Silicon and Intel app, bundled ADB, drag-to-install DMG, and signing/notarization support.
- Automatic backend recovery, parent-exit cleanup, and migration from the initial CLI launch agent.
- English and Russian help, MIT license, source audit, contribution guidance, and CI preparation.

## 0.1.0 — 2026-09-13

- Initial Android shared-storage drive using native macOS WebDAV and ADB.
- Streaming transfers, atomic uploads, safe COPY/MOVE replacement, stable mounts, and Finder AppleDouble compatibility.
