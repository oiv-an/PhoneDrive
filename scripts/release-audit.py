#!/usr/bin/env python3
"""Audit the explicitly selected public source tree, optionally create its ZIP."""
import argparse
import hashlib
from pathlib import Path
import re
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
ROOT_FILES = ['README.md', 'README.ru.md', 'LICENSE', 'VERSION', 'CHANGELOG.md',
              'CONTRIBUTING.md', 'SECURITY.md', 'Makefile', 'go.mod', 'go.sum', '.gitignore', '.gitattributes']
DIRECTORIES = ['app', 'cmd', 'internal', 'scripts', 'third_party', 'docs', '.github']
SKIP = {'__pycache__', '.DS_Store'}

def public_files():
    files = [ROOT / name for name in ROOT_FILES if (ROOT / name).is_file()]
    for name in DIRECTORIES:
        directory = ROOT / name
        if directory.is_symlink():
            raise SystemExit('Source directory must not be a symlink: ' + name)
        for path in directory.rglob('*'):
            if any(part in SKIP for part in path.parts) or path.suffix == '.pyc':
                continue
            if path.is_symlink():
                raise SystemExit('Public source must not contain symlinks: ' + str(path.relative_to(ROOT)))
            if path.is_file():
                files.append(path)
    return sorted(files)

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--archive', action='store_true')
    args = parser.parse_args()
    files = public_files()
    patterns = {
        'absolute personal home path': re.compile(rb'/(?:Users|home)/[A-Za-z0-9_.-]+/'),
        'private key': re.compile(rb'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----'),
        'GitHub token': re.compile(rb'(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{50,})'),
        'saved private endpoint': re.compile(rb'http://127\.0\.0\.1:[0-9]+/[A-Za-z0-9_-]{40,}/'),
        'phone serial': re.compile(rb'\b(?=[A-Z0-9]{14,20}\b)(?=[A-Z0-9]*[0-9])[A-Z0-9]{14,20}\b'),
    }
    issues = []
    allowed = {p.relative_to(ROOT).as_posix() for p in files}
    if (ROOT / '.git').exists():
        result = subprocess.run(['git', 'ls-files', '-z'], cwd=ROOT, capture_output=True, check=True)
        for name in result.stdout.decode().split('\0'):
            if name and name not in allowed:
                issues.append(name + ': tracked file is outside the public source allowlist')
    for path in files:
        data = path.read_bytes()
        relative = path.relative_to(ROOT).as_posix()
        for reason, pattern in patterns.items():
            if pattern.search(data):
                issues.append(relative + ': ' + reason)
        if len(data) > 2 * 1024 * 1024:
            issues.append(relative + ': unexpected large source file')
    if issues:
        raise SystemExit('\n'.join(issues))
    print('Public source audit passed: ' + str(len(files)) + ' files; runtime state and build outputs excluded.')
    if args.archive:
        version = (ROOT / 'VERSION').read_text().strip()
        dist = ROOT / 'dist'
        dist.mkdir(exist_ok=True)
        target = dist / ('PhoneDrive-' + version + '-source.zip')
        with zipfile.ZipFile(target, 'w', zipfile.ZIP_DEFLATED) as archive:
            for path in files:
                archive.write(path, 'PhoneDrive/' + path.relative_to(ROOT).as_posix())
        with target.open('rb') as stream:
            checksum = hashlib.file_digest(stream, 'sha256').hexdigest()
        target.with_suffix(target.suffix + '.sha256').write_text(checksum + '  ' + target.name + '\n')
        print('Source archive: ' + str(target))

if __name__ == '__main__':
    main()
