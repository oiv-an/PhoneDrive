# Third-party components

Original PhoneDrive code is under the PolyForm Noncommercial License 1.0.0 from version 0.3.0 (0.2.0 and earlier: MIT); see `../LICENSE`. The project is an independent implementation and does not include MacDroid code or branding.

- `golang.org/x/net/webdav`: pinned in `go.mod` / `go.sum`, BSD-3-Clause. License in `x-net-LICENSE`.
- Go runtime and standard library: BSD-3-Clause. The builder copies the toolchain's full license into the app.
- Android Debug Bridge: Android Open Source Project and its dependencies. The official macOS archive is pinned by version, URL, and SHA-256 in `adb.lock.json`. The builder copies the complete upstream `NOTICE.txt` into the app; its licenses remain authoritative for ADB and included dependencies. The original ADB executable is not stored in this Git repository.
- AppKit, Foundation, ServiceManagement, and the built-in WebDAV client are macOS system components, not redistributed frameworks.

The generated application includes these notices under `Contents/Resources/Licenses/`, plus `BuildInfo.json` identifying the exact ADB input. Release signing changes the ADB executable's code signature; the recorded original SHA-256 is taken before signing. No ADB source changes are made.
