# Security

PhoneDrive grants Finder the read/write access already granted to ADB by the Android device. It does not bypass Android access controls. The local server is restricted to IPv4 loopback and private random endpoints; it is not designed to defend against a malicious process running as the same macOS user.

Do not put ADB keys, runtime state, secret mount URLs, device serial numbers, private file names, or unredacted logs into public issues. For a suspected vulnerability, use the repository's private vulnerability reporting feature if enabled. If unavailable, open an issue asking for a private reporting channel without including exploit details or private data.

The maintainer should enable private vulnerability reporting and secret scanning before the first public release. No external reporting address has been configured in this source tree.
