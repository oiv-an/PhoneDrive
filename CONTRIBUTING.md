# Contributing

Use macOS, Xcode Command Line Tools or Xcode, Go 1.26+, and Python 3.11+. Read `docs/ARCHITECTURE.md` before changing file operations.

Run `make test check`, `make dmg`, and `make audit`. Tests use fake storage; no phone is required. For transfer changes, include a regression for the observable failure and preservation of existing data. Do not replace failure tests with tests that only mirror the implementation.

Keep the app quiet on launch. User choices in macOS Login Items must remain authoritative. Keep device identifiers, connection URLs, ADB keys, logs, and machine-specific paths out of commits and issue attachments. Never walk or recursively delete a mounted `Volumes` directory while collecting a report or cleaning builds.

Describe the concrete before/after behavior and relevant validation in pull requests. Real-device tests must be clearly distinguished from mock tests and cross-compilation. By contributing you agree that your contribution is licensed to the project owner for distribution under the project's license (PolyForm Noncommercial 1.0.0) and under commercial licenses and App Store terms offered by the project owner.
