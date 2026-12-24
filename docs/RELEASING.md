# Publishing the project and a release

## First public repository

The source tree is prepared for a public repository named `PhoneDrive`. Suggested description: **Android shared storage in macOS Finder. Source-available USB file transfer with a small menu bar app, free for noncommercial use.** Suggested topics: `macos`, `android`, `finder`, `adb`, `webdav`, `swift`, `golang`.

1. Run `make test check audit` and `make dmg source`.
2. Review the source-only archive in `dist/`. The runtime state, private connection URLs, phone serial numbers, test outputs, caches, and app binaries must not enter Git history.
3. Create an empty public GitHub repository, connect this local repository to its actual URL, and commit/push only reviewed source files. Use the maintainer's chosen public Git author identity. This project does not invent a GitHub account or remote URL.
4. Enable private vulnerability reporting, secret scanning where available, and branch protection for the build workflow. The workflow uses read-only repository permissions and does not publish releases.
5. After CI passes, create a draft `v0.2.0` release and attach the DMG, source ZIP, and their SHA-256 files. State whether the binary is notarized. Publish the draft after review.

Never upload `~/Library/Application Support/PhoneDrive/`, `.deps/`, `.cache/`, `test-results/`, or private signing files. The source archive is built from an explicit allowlist. The audit detects common identifiers/secrets but does not replace review of newly added files.

## Signing and notarization

The default build is locally/ad-hoc signed, with no Apple Developer ID certificate. It works as a local build, but a quarantined download may be rejected by Gatekeeper. Do not describe it as notarized or as opening without an Apple warning.

For a normal public download, provision a **Developer ID Application** certificate and a `notarytool` keychain profile on the build Mac. Keep credentials outside the repository. Then run:

```sh
python3 scripts/build-app.py --dmg \
  --identity 'Developer ID Application: Your Name (TEAMID)' \
  --notarize-profile 'phonedrive-release'
```

The script signs the bundled helpers and app with hardened runtime, submits the app archive to Apple's notary service, staples the app, builds/signs the DMG, notarizes it, staples it, and writes its SHA-256. It stops on any failure. The default GitHub workflow intentionally creates ad-hoc artifacts without signing secrets; use a separate trusted release environment for notarization.

Follow [Apple's notarization documentation](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution). Do not disable Gatekeeper globally or add broad entitlements to make signing succeed.

## Release checks

- Verify the installed app's menu and login toggle on macOS. Disable, quit/reopen, confirm it stays disabled, then enable again. Check macOS Login Items, not just a stored preference.
- Confirm one app-owned backend, migration from the prototype, parent-exit cleanup, and reconnection after a backend restart.
- On a real authorized device, test Finder copy in both directions and a fresh uncached transfer with hashes. Include a directory, Unicode, overwrite, cancellation, unplug/reconnect, and manual ejection.
- Inspect the DMG as a mounted read-only image and check the copied app signature. Test a downloaded/quarantined copy on a clean user profile before calling a release notarized and ready for general distribution.
- Increment `VERSION`, update the changelog, and record the actual test platforms. Cross-compilation is not a physical Intel compatibility test.

## Draft release text

PhoneDrive 0.2.0 brings Android shared storage into Finder over USB. Install by dragging the app into Applications; use its menu bar icon to open the phone or change Launch at login. ADB is bundled and no Android companion app or kernel extension is required.

Requires macOS 13+ and authorized USB debugging on a compatible Android device. This release includes universal Apple Silicon/Intel binaries; real-device testing has been performed on Apple Silicon. Private Android app data is inaccessible. Consult the release's signing status before downloading.
