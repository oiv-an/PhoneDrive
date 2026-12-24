# Architecture

The AppKit menu bar app owns one Go child process. It uses Apple's `SMAppService.mainApp` for login registration. On a normal quit the app terminates its child and waits for drive cleanup. The child watches its parent PID and exits if the app crashes. The app restarts an unexpectedly exited child with a delay. A per-user file lock prevents two backends owning the same mount directory.

The first CLI prototype's exact per-user launch agent is recognized and retired during migration. Its settings and stable connection endpoints are preserved. Unrelated launch agents and ADB keys are not modified.

```text
Finder → macOS WebDAV client → loopback PhoneDrive server → local ADB server → USB → Android shared storage
```

## File operations

ADB sync v2 provides 64-bit sizes and directory metadata. Contents stream in 64 KiB blocks. Metadata requests do not read whole files. HTTP ranges work by reopening and skipping the preceding bytes; large random seeks are consequently expensive. The macOS WebDAV client can cache entire files on the Mac, so local disk space is also needed.

Uploads use unique `.phonedrive-upload-*` sibling files. The final name is committed only after a complete request body and Android's write acknowledgment. Failed or truncated uploads preserve the old target. Cancellation may leave a recovery file when a disconnected phone cannot accept cleanup commands.

Directory replacement uses a backup name and rollback on an ordinary error. Physical disconnection between renames can leave the backup. Recovery files are intentionally not deleted in bulk. Inspect them before removal.

COPY stages a tree before committing it. MOVE avoids pre-deleting the destination in the WebDAV library. Mutations reserve only conflicting content paths: Finder concurrently streams the main file and writes AppleDouble sidecars, so unrelated paths must not block behind a volume-wide upload lock. Overlapping content mutations return 423 for retry. DAV locks and properties use their own synchronization.

Path confinement rejects traversal, NULs, and symlink ancestors. Permission failures remain errors. Properties are stored locally per volume. The listener accepts its exact Host and private URL prefix, rejects browser Origin headers, limits metadata bodies, and rejects infinite-depth PROPFIND. The URL is a local capability; another process running as the same macOS user may be able to obtain it.

## Transfer progress and updates

The backend keeps an in-memory tracker of streaming files and writes `transfers.json` to the state directory when it changes, at most every 400 ms. The macOS WebDAV client fetches one file with several range requests; they are merged into one transfer and a download is counted once, when it has been read to the end. Finder metadata files are not shown. The app polls this file to draw the progress panel and the menu bar percentage.

The GitHub build updates itself from GitHub Releases: it downloads `PhoneDrive-<version>-universal.zip`, checks the bundle identifier, the version, and that the code signature belongs to the publisher Developer ID team, quits normally so the phone is unmounted, and a detached script replaces the bundle and reopens it. An update never starts while a transfer is active. A Mac App Store build must be compiled without this updater.

## Mac App Store variant

`scripts/build-app.py --appstore` compiles the app with the `APPSTORE` flag: no updater, App Sandbox entitlements (`app/PhoneDrive.entitlements`), and helpers that inherit the sandbox (`app/Helper.entitlements`). App Sandbox rejects `/sbin/mount_webdav`, and NetFS refuses to mount from a helper process (error -6607), so the backend runs with `--external-mount`: it serves the volume, creates the mount directory inside the app container, and reports `awaiting_mount`; the app itself calls `NetFSMountURLSync` (`app/StoreMount.swift`). NetFS names the volume after the last URL path segment, so this variant serves each volume at `/<token>/<volume name>/`. macOS reports such a long mount source truncated; ownership checks compare it as a prefix that still contains the whole token. State lives in `~/Library/Containers/<bundle id>/Data/Library/Application Support/PhoneDrive/`, and the sandboxed ADB keeps its own key there, so the phone asks to allow the Mac once more.

## Mount lifecycle

Only already-authorized USB devices are exposed by default. Stable endpoint secrets and the listener port survive restarts. Mount ownership is checked against both the mount point and exact source URL before cleanup. Manual ejection persists until reconnect or a backend restart. Transport IDs distinguish rapid reconnects and wake events. Eligible removable SD roots are discovered when a device is first connected.

`mount_webdav -S` suppresses system authentication and nonresponsive-server dialogs. Apple's client deliberately skips quota/statfs requests in this mode, so Finder may show free space as `--`; the server itself exposes the phone's actual quota. See the [Apple client implementation](https://github.com/apple-oss-distributions/webdavfs/blob/main/mount.tproj/webdav_file.c).

## Validation scope

The initial backend was exercised on Apple Silicon/macOS 26 with a Huawei Android 12 phone: 32 MiB binary uploads, an uncached download, SHA-256 equality, Unicode, folders, rename, replacement, and empty files passed. Actual Finder paste to the phone also passed after fixing concurrent AppleDouble writes. A GUI download check was interrupted by physical disconnection; the mounted-filesystem download check had passed. Intel binaries are cross-compiled and checked structurally; a physical Intel Mac has not been tested.

Automated tests cover protocol fragmentation, 64-bit metadata, upload failure and cancellation, COPY/MOVE rollback, ranges, locks, properties, confinement, and concurrent sidecar writes. App tests verify first-launch opt-in, persistent opt-out, respecting macOS revocation, registration failures, and stale backend status rejection. Neither CI nor a local test can replace a real-device compatibility matrix.

For an explicitly authorized live check, `scripts/verify-live.py` creates a unique folder under Download, performs the round trip, and deletes only that folder. Local outputs may contain device details and are excluded from the repository and source archive.

## Upstream references

- [Android Debug Bridge](https://developer.android.com/tools/adb)
- [ADB file sync protocol](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/file_sync_protocol.h)
- [Apple ServiceManagement](https://developer.apple.com/documentation/servicemanagement/smappservice)
- [Go WebDAV package](https://pkg.go.dev/golang.org/x/net/webdav)
