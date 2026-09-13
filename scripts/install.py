#!/usr/bin/env python3
"""Install the generated app; the app manages its own macOS login item."""
import argparse
from pathlib import Path
import plistlib
import shutil
import subprocess
import uuid

ROOT = Path(__file__).resolve().parents[1]
BUNDLE_ID = 'org.phonedrive.PhoneDrive'
p = argparse.ArgumentParser(description=__doc__)
p.add_argument('--destination', type=Path, default=Path('/Applications/PhoneDrive.app'))
p.add_argument('--no-launch', action='store_true')
p.add_argument('--uninstall', action='store_true', help='remove the app and its login item, retain local state')
args = p.parse_args()
destination = args.destination.expanduser().absolute()
source = ROOT / 'build/PhoneDrive.app'

def run(*argv):
    return subprocess.run([str(a) for a in argv], check=True, capture_output=True, text=True)

def verify_app(path):
    info = plistlib.loads((path / 'Contents/Info.plist').read_bytes())
    if info.get('CFBundleIdentifier') != BUNDLE_ID:
        raise SystemExit('Refusing to replace an unrelated application: ' + str(path))
    run('/usr/bin/codesign', '--verify', '--deep', '--strict', path)

if destination.exists():
    verify_app(destination)
    running = run('/bin/ps', '-axo', 'comm=').stdout.splitlines()
    if str(destination / 'Contents/MacOS/PhoneDrive') in (x.strip() for x in running):
        raise SystemExit('Quit PhoneDrive from its menu bar icon before updating or uninstalling.')

if args.uninstall:
    if destination.exists():
        run(destination / 'Contents/MacOS/PhoneDrive', '--disable-login')
        shutil.rmtree(destination)
    print('PhoneDrive removed. Local state was retained; phone files and ADB keys were not touched.')
    raise SystemExit(0)

if not source.is_dir():
    raise SystemExit('Build the app first: make app')
verify_app(source)
destination.parent.mkdir(parents=True, exist_ok=True)
staged = destination.parent / ('.PhoneDrive-install-' + uuid.uuid4().hex + '.app')
backup = destination.parent / ('.PhoneDrive-previous-' + uuid.uuid4().hex + '.app')
try:
    run('/usr/bin/ditto', source, staged)
    verify_app(staged)
    if destination.exists():
        destination.rename(backup)
    try:
        staged.rename(destination)
    except Exception:
        if backup.exists():
            backup.rename(destination)
        raise
    if backup.exists():
        shutil.rmtree(backup)
finally:
    if staged.exists():
        shutil.rmtree(staged)
if not args.no_launch:
    run('/usr/bin/open', '-g', destination)
print('Installed: ' + str(destination))
print('The phone icon provides Settings > Launch at login. Automatic startup is enabled on first launch.')
