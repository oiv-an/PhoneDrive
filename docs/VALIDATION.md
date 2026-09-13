# Validation record — 0.2.0

Local release preparation, 2026-09-13. This is an observed test record, not a compatibility guarantee for every Android device.

| Check | Result | Scope |
| --- | --- | --- |
| Go tests with race detector and vet | Passed | Mock ADB/storage, transfer failures, concurrency, WebDAV behavior |
| App core tests | Passed | Login opt-in/opt-out, system revocation, error handling, stale status |
| Native settings window | Passed | Visual inspection on Apple Silicon, macOS 26.6.2, Russian interface |
| Disable login in the actual UI | Passed | Checkbox off; `SMAppService` reports `notRegistered` |
| Quit/update/reopen with login disabled | Passed | Checkbox stays off; no automatic opt-in is repeated |
| Re-enable login in the actual UI | Passed | Checkbox on; `SMAppService` reports `enabled` |
| Quit using the application menu | Passed | Backend stops and writes stopped state |
| Owning app exit | Passed | Backend detects parent exit and stops |
| Unexpected backend exit | Passed | App starts a replacement backend and returns to waiting for phone |
| Prototype migration | Passed | Original owned launch job retired; one app-owned backend |
| Universal packaging | Passed | App, backend, and bundled ADB include arm64 and x86_64 |
| Installer | Passed | DMG checksum valid; read-only mount contains app and Applications shortcut; copied app signature verifies; bundled backend reports 0.2.0 |
| Public source audit | Passed | Explicit source allowlist; no private runtime state or detected personal paths/keys/serials |
| Apple notarization | Not performed | No Developer ID signing identity available on the build Mac |
| Physical Intel Mac | Not tested | Cross-compilation and package structure checked only |
| Login after a full macOS logout/reboot | Not performed | Registration, opt-out persistence, and actual macOS service status checked without interrupting the user's session |
| Phone transfer in the packaging run | Not repeated | Phone was physically disconnected |

The earlier backend validation on a Huawei Android 12 phone passed 32 MiB transfers in both directions through the mounted filesystem, uncached reads with SHA-256 checks, and actual Finder paste to the phone. The GUI download check was interrupted when the phone was disconnected. No new claim of a completed GUI round trip is made for this release.

GitHub Actions is configured and its workflow YAML was parsed locally. Hosted CI has not run until this source is pushed to a repository. Detailed local reports are intentionally excluded from the public archive because they can contain device information.
