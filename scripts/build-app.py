#!/usr/bin/env python3
"""Build a self-contained universal macOS app and optional drag-to-install DMG."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
VERSION = (ROOT / 'VERSION').read_text().strip()
BUNDLE_ID = 'org.phonedrive.PhoneDrive'
p = argparse.ArgumentParser(description=__doc__)
p.add_argument('--adb', type=Path, help='use this ADB and its sibling NOTICE.txt instead of the pinned download')
p.add_argument('--dmg', action='store_true')
p.add_argument('--appstore', action='store_true', help='sandboxed Mac App Store variant in build/appstore: no updater, the app mounts through NetFS')
p.add_argument('--bundle-id', default=BUNDLE_ID, help='override the bundle identifier (development runs next to the installed app)')
p.add_argument('--identity', default=os.environ.get('CODE_SIGN_IDENTITY', '-'), help='Developer ID Application identity; default: ad-hoc local signing')
p.add_argument('--notarize-profile', default=os.environ.get('NOTARYTOOL_PROFILE'), help='existing notarytool keychain profile')
args = p.parse_args()
if args.notarize_profile and args.identity == '-':
    p.error('Notarization requires a Developer ID Application identity.')
if args.appstore and (args.dmg or args.notarize_profile):
    p.error('The Mac App Store variant is delivered through App Store Connect, not as a notarized DMG.')
BUNDLE_ID = args.bundle_id

env = os.environ.copy()
env['GOCACHE'] = str(ROOT / '.cache/go-build')
env['GOMODCACHE'] = str(ROOT / '.cache/go-mod')
env['MACOSX_DEPLOYMENT_TARGET'] = '13.0'

def run(*command, capture=False, extra_env=None):
    return subprocess.run([str(x) for x in command], cwd=ROOT, env={**env, **(extra_env or {})},
                          check=True, text=True, capture_output=capture)

def digest(file):
    with open(file, 'rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()

lock = json.loads((ROOT / 'third_party/adb.lock.json').read_text())
if args.adb:
    adb = args.adb.resolve()
else:
    cache = ROOT / '.deps'
    cache.mkdir(exist_ok=True)
    archive = cache / ('platform-tools-' + lock['version'] + '-darwin.zip')
    if not archive.exists() or digest(archive) != lock['sha256']:
        temporary = archive.with_suffix('.download')
        run('/usr/bin/curl', '--fail', '--location', '--proto', '=https', '--tlsv1.2', '--retry', '2',
            '--output', temporary, lock['url'])
        if digest(temporary) != lock['sha256']:
            temporary.unlink()
            raise SystemExit('The official ADB archive does not match the pinned SHA-256.')
        temporary.replace(archive)
    extracted = cache / ('adb-' + lock['version'])
    extracted.mkdir(exist_ok=True)
    with zipfile.ZipFile(archive) as z:
        for name in ['platform-tools/adb', 'platform-tools/NOTICE.txt', 'platform-tools/source.properties']:
            target = extracted / Path(name).name
            target.write_bytes(z.read(name))
    adb = extracted / 'adb'
    adb.chmod(0o755)

notice = adb.parent / 'NOTICE.txt'
if not adb.is_file() or not notice.is_file():
    raise SystemExit('ADB and its complete sibling NOTICE.txt are required.')
architectures = run('/usr/bin/lipo', '-archs', adb, capture=True).stdout.split()
if not {'arm64', 'x86_64'}.issubset(architectures):
    raise SystemExit('A universal arm64 + x86_64 ADB binary is required.')

build = ROOT / 'build' / 'appstore' if args.appstore else ROOT / 'build'
build.mkdir(parents=True, exist_ok=True)
app = build / 'PhoneDrive.app'
if app.exists():
    shutil.rmtree(app)  # Only the generated bundle, never runtime state or Volumes.
macos = app / 'Contents/MacOS'
helpers = app / 'Contents/Helpers'
resources = app / 'Contents/Resources'
licenses = resources / 'Licenses'
for directory in [macos, helpers, licenses]:
    directory.mkdir(parents=True, exist_ok=True)

go = shutil.which('go')
if not go:
    raise SystemExit('Go is required to build from source. See README.md.')

swift_sources = ['app/Core.swift', 'app/Panels.swift', 'app/PhoneDriveApp.swift']
if args.appstore:
    swift_sources += ['-D', 'APPSTORE', '-framework', 'NetFS', 'app/StoreMount.swift']
else:
    swift_sources += ['app/Updater.swift', 'app/UpdateWindow.swift']
print('Building PhoneDrive ' + VERSION + ' for Apple Silicon and Intel…', flush=True)
for swift_arch, go_arch in [('arm64', 'arm64'), ('x86_64', 'amd64')]:
    run(go, 'build', '-trimpath', '-ldflags=-s -w -X phonedrive/internal/agent.Version=' + VERSION,
        '-o', build / ('backend-' + swift_arch), './cmd/phonedrive', extra_env={'GOOS': 'darwin', 'GOARCH': go_arch, 'CGO_ENABLED': '0'})
    run('/usr/bin/xcrun', 'swiftc', '-swift-version', '5', '-O', '-target', swift_arch + '-apple-macos13.0',
        '-module-cache-path', ROOT / '.cache/swift', '-o', build / ('menubar-' + swift_arch),
        *swift_sources)
run('/usr/bin/lipo', '-create', build / 'backend-arm64', build / 'backend-x86_64', '-output', helpers / 'phonedrive')
run('/usr/bin/lipo', '-create', build / 'menubar-arm64', build / 'menubar-x86_64', '-output', macos / 'PhoneDrive')
shutil.copyfile(adb, helpers / 'adb')
(helpers / 'adb').chmod(0o755)
info = plistlib.loads((ROOT / 'app/Info.plist').read_bytes())
info['CFBundleShortVersionString'] = VERSION
info['CFBundleVersion'] = VERSION
info['CFBundleIdentifier'] = BUNDLE_ID
(app / 'Contents/Info.plist').write_bytes(plistlib.dumps(info))
shutil.copyfile(ROOT / 'LICENSE', licenses / 'PhoneDrive-LICENSE.txt')
shutil.copyfile(ROOT / 'third_party/x-net-LICENSE', licenses / 'x-net-BSD.txt')
shutil.copyfile(notice, licenses / 'ADB-NOTICE.txt')
goroot = Path(run(go, 'env', 'GOROOT', capture=True).stdout.strip())
go_license = next((p for p in [goroot / 'LICENSE', goroot.parent / 'LICENSE'] if p.is_file()), None)
if go_license is None:
    raise SystemExit('Go LICENSE was not found in GOROOT or its parent directory.')
shutil.copyfile(go_license, licenses / 'Go-BSD.txt')
iconset = build / 'AppIcon.iconset'
if iconset.exists():
    shutil.rmtree(iconset)
run('/usr/bin/xcrun', 'swift', '-module-cache-path', ROOT / '.cache/swift', 'scripts/make-icon.swift', iconset)
run('/usr/bin/iconutil', '-c', 'icns', iconset, '-o', resources / 'AppIcon.icns')

manifest = {'version': VERSION, 'architectures': ['arm64', 'x86_64'], 'minimum_macos': '13.0',
            'signing': 'ad-hoc' if args.identity == '-' else 'Developer ID',
            'adb_version_output': run(adb, 'version', capture=True).stdout.splitlines()[:2],
            'adb_original_sha256': digest(adb), 'adb_upstream': lock if not args.adb else {'source': 'explicit build input'},
            'go_version': run(go, 'version', capture=True).stdout.strip()}
(resources / 'BuildInfo.json').write_text(json.dumps(manifest, indent=2) + '\n')

def sign(target, identifier=None, entitlements=None):
    command = ['/usr/bin/codesign', '--force', '--sign', args.identity, '--options', 'runtime']
    command += ['--timestamp'] if args.identity != '-' else ['--timestamp=none']
    if identifier:
        command += ['--identifier', identifier]
    if entitlements:
        command += ['--entitlements', ROOT / entitlements]
    run(*command, target)

for binary in ['adb', 'phonedrive']:
    sign(helpers / binary, BUNDLE_ID + '.' + binary, 'app/Helper.entitlements' if args.appstore else None)
sign(app, entitlements='app/PhoneDrive.entitlements' if args.appstore else None)
run('/usr/bin/codesign', '--verify', '--deep', '--strict', app)
# Helpers that inherit a sandbox cannot be started outside the sandboxed app.
if not args.appstore:
    if run(helpers / 'phonedrive', 'version', capture=True).stdout.strip() != VERSION:
        raise SystemExit('The bundled backend failed its version smoke check.')
    run(helpers / 'adb', 'version', capture=True)

dist = ROOT / 'dist'
dist.mkdir(exist_ok=True)
if args.notarize_profile:
    zipped = dist / ('PhoneDrive-' + VERSION + '-notarization.zip')
    zipped.unlink(missing_ok=True)
    run('/usr/bin/ditto', '-c', '-k', '--keepParent', app, zipped)
    run('/usr/bin/xcrun', 'notarytool', 'submit', zipped, '--keychain-profile', args.notarize_profile, '--wait')
    run('/usr/bin/xcrun', 'stapler', 'staple', app)
    run('/usr/bin/xcrun', 'stapler', 'validate', app)
    zipped.unlink()

if args.dmg:
    stage = ROOT / '.release-staging'
    if stage.exists():
        shutil.rmtree(stage)
    stage.mkdir()
    run('/usr/bin/ditto', app, stage / app.name)
    (stage / 'Applications').symlink_to('/Applications')
    (stage / 'Install.txt').write_text(
        'PhoneDrive ' + VERSION + '\n\nDrag PhoneDrive to Applications, then open it once.\n'
        'Use the phone icon in the menu bar. Settings > Launch at login controls automatic startup.\n'
        'Enable USB debugging on Android and allow this Mac.\n\n'
        'Перетащите PhoneDrive в Applications (Программы) и откройте один раз.\n'
        'Значок телефона появится в верхней строке меню. Настройки → Автозапуск при входе.\n'
        'На Android включите отладку по USB и разрешите подключение этому Mac.\n', encoding='utf-8')
    dmg = dist / ('PhoneDrive-' + VERSION + '-universal.dmg')
    dmg.unlink(missing_ok=True)
    run('/usr/bin/hdiutil', 'create', '-volname', 'PhoneDrive', '-srcfolder', stage,
        '-format', 'UDZO', '-fs', 'HFS+', '-ov', dmg)
    if args.identity != '-':
        sign(dmg)
    if args.notarize_profile:
        run('/usr/bin/xcrun', 'notarytool', 'submit', dmg, '--keychain-profile', args.notarize_profile, '--wait')
        run('/usr/bin/xcrun', 'stapler', 'staple', dmg)
        run('/usr/bin/xcrun', 'stapler', 'validate', dmg)
    (dist / (dmg.name + '.sha256')).write_text(digest(dmg) + '  ' + dmg.name + '\n')
    shutil.rmtree(stage)
    print('Installer: ' + str(dmg))
    # The in-app updater downloads this archive from the GitHub release.
    update = dist / ('PhoneDrive-' + VERSION + '-universal.zip')
    update.unlink(missing_ok=True)
    run('/usr/bin/ditto', '-c', '-k', '--keepParent', app, update)
    (dist / (update.name + '.sha256')).write_text(digest(update) + '  ' + update.name + '\n')
    print('Update archive: ' + str(update))
print('Application: ' + str(app))
