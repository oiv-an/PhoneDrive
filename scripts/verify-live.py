#!/usr/bin/env python3
"""Exercise the real macOS mounted filesystem, using only a new test folder."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import time
import uuid

p = argparse.ArgumentParser()
p.add_argument('--state-dir', required=True)
p.add_argument('--adb', default='/Applications/PhoneDrive.app/Contents/Helpers/adb')
p.add_argument('--output', required=True)
args = p.parse_args()
state = json.loads((Path(args.state_dir) / 'status.json').read_text())
mount = next(m for m in state['mounts'] if m['status'] == 'mounted')
volume = Path(mount['mount_path'])
output = Path(args.output)
output.mkdir(parents=True, exist_ok=True)
folder = 'PhoneDrive проверка ' + uuid.uuid4().hex[:12]
remote = volume / 'Download' / folder
phone_folder = mount['android_root'] + '/Download/' + folder
source = output / 'source.bin'

def digest(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for block in iter(lambda: f.read(1024 * 1024), b''):
            h.update(block)
    return h.hexdigest()

def shell(command):
    return subprocess.check_output([args.adb, '-s', mount['serial'], 'shell', command], text=True).strip()

with source.open('wb') as f:
    for _ in range(32):
        f.write(os.urandom(1024 * 1024))
expected = digest(source)
created = False
result = {'bytes': source.stat().st_size, 'sha256': expected, 'checks': []}
started = time.monotonic()
try:
    remote.mkdir()
    created = True
    name = "Файл с пробелами & ' кавычкой.bin"
    target = remote / name
    t = time.monotonic()
    shutil.copyfile(source, target)
    result['upload_seconds'] = round(time.monotonic() - t, 2)
    phone_hash = shell('sha256sum -- ' + shlex.quote(phone_folder + '/' + name)).split()[0]
    assert phone_hash == expected, ('phone_hash_mismatch', phone_hash)
    result['checks'].append('Mac to phone: SHA-256 matches on Android')

    # Create a second name directly on Android. The macOS WebDAV cache has
    # never seen this file, so the download must traverse the real backend.
    cold_name = 'Создано на телефоне.bin'
    shell('cp -- ' + shlex.quote(phone_folder + '/' + name) + ' ' + shlex.quote(phone_folder + '/' + cold_name))
    returned = output / 'returned.bin'
    t = time.monotonic()
    shutil.copyfile(remote / cold_name, returned)
    result['download_seconds'] = round(time.monotonic() - t, 2)
    assert digest(returned) == expected
    result['checks'].append('Phone to Mac, uncached file: SHA-256 matches')

    renamed = remote / 'Переименовано.bin'
    target.rename(renamed)
    assert not target.exists() and renamed.exists()
    result['checks'].append('Rename through mounted filesystem')

    (remote / 'Пустая папка').mkdir()
    (remote / 'Пустой файл.txt').write_bytes(b'')
    (remote / 'Замена.txt').write_text('Старое содержимое', encoding='utf-8')
    (remote / 'Замена.txt').write_text('Новое содержимое', encoding='utf-8')
    assert shell('cat -- ' + shlex.quote(phone_folder + '/Замена.txt')) == 'Новое содержимое'
    result['checks'].append('Create folders, zero-byte files, replace existing file')

    nested = remote / 'Вложенная папка'
    nested.mkdir()
    (nested / 'Кириллица.txt').write_text('Привет, Finder! 👋\n', encoding='utf-8')
    tree = output / 'returned-folder'
    shutil.copytree(nested, tree)
    assert (tree / 'Кириллица.txt').read_text() == 'Привет, Finder! 👋\n'
    result['checks'].append('Copy a folder and preserve Unicode content')
    result['status'] = 'passed'
finally:
    if created:
        shutil.rmtree(remote)
        assert shell('if test -e ' + shlex.quote(phone_folder) + '; then echo present; else echo absent; fi') == 'absent'
        result['checks'].append('Only the newly created phone test folder was removed')
    result['total_seconds'] = round(time.monotonic() - started, 2)
    (output / 'result.json').write_text(json.dumps(result, indent=2, ensure_ascii=False) + '\n')
print(json.dumps(result, indent=2, ensure_ascii=False), flush=True)
