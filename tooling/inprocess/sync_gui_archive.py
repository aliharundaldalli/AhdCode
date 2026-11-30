#!/usr/bin/env python3
"""Regenerate the in-process GUI archive from cmd/ahdgui.

The archive (internal/backend/golang/ahdruntime/guivendor/gui.tar.gz) holds:

  core/<file>.go   every non-test, non-driver source file of cmd/ahdgui,
                   byte for byte (see the driver list in cmd/ahdgui/serve.go)
  vendor/...       `go mod vendor` output for the core's only third-party
                   dependency, golang.org/x/image, at the exact versions
                   cmd/ahdgui/go.mod resolves (x/image, x/text, x/sys)

It is deterministic: sorted names, mode 0644, zero timestamps and owners.
TestGUICoreArchiveMatchesTheHelper fails whenever the helper changes and this
script has not been re-run. Run it at development time only; it needs the Go
module cache (or network) for `go mod vendor`, which an AhdCode build never
does.
"""
import gzip
import io
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
HELPER = ROOT / 'cmd/ahdgui'
OUTPUT = ROOT / 'internal/backend/golang/ahdruntime/guivendor/gui.tar.gz'
DRIVER_FILES = {'main.go', 'window.go', 'keys.go', 'dialog_darwin.go', 'dialog_windows.go',
                'dialog_other.go', 'dialog_fallback.go'}
MODULES = ['golang.org/x/image', 'golang.org/x/text', 'golang.org/x/sys']
PACKAGES = ['golang.org/x/image/draw', 'golang.org/x/image/font', 'golang.org/x/image/font/gofont/goregular',
            'golang.org/x/image/font/opentype', 'golang.org/x/image/math/fixed']


def core_files():
    return sorted(p for p in HELPER.glob('*.go') if not p.name.endswith('_test.go') and p.name not in DRIVER_FILES)


def pinned_versions():
    text = (HELPER / 'go.mod').read_text()
    versions = {}
    for module in MODULES:
        match = re.search(r'^\s*' + re.escape(module) + r' (v\S+)', text, re.M)
        if not match:
            raise SystemExit(f'{module} is not in cmd/ahdgui/go.mod')
        versions[module] = match.group(1)
    return versions


def vendor_tree(versions):
    work = Path(tempfile.mkdtemp(prefix='ahdgui-vendor-'))
    try:
        requires = '\n'.join(f'\t{m} {v}' for m, v in versions.items())
        (work / 'go.mod').write_text(f'module guivendor\n\ngo 1.26\n\nrequire (\n{requires}\n)\n')
        shutil.copy(HELPER / 'go.sum', work / 'go.sum')
        imports = '\n'.join(f'\t_ "{p}"' for p in PACKAGES)
        (work / 'main.go').write_text(f'package main\n\nimport (\n{imports}\n)\n\nfunc main() {{}}\n')
        env = dict(os.environ, GOFLAGS='-mod=mod', GOTOOLCHAIN='local')
        subprocess.run(['go', 'mod', 'vendor'], cwd=work, env=env, check=True)
        files = {}
        for path in sorted((work / 'vendor').rglob('*')):
            if path.is_file():
                files[path.relative_to(work).as_posix()] = path.read_bytes()
        return files
    finally:
        shutil.rmtree(work)


def main():
    entries = {f'core/{p.name}': p.read_bytes() for p in core_files()}
    entries.update(vendor_tree(pinned_versions()))
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode='w', format=tarfile.USTAR_FORMAT) as archive:
        for name in sorted(entries):
            info = tarfile.TarInfo(name)
            info.size, info.mode, info.mtime = len(entries[name]), 0o644, 0
            info.uid = info.gid = 0
            info.uname = info.gname = ''
            archive.addfile(info, io.BytesIO(entries[name]))
    compressed = io.BytesIO()
    with gzip.GzipFile(fileobj=compressed, mode='wb', mtime=0, compresslevel=9) as stream:
        stream.write(raw.getvalue())
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_bytes(compressed.getvalue())
    print(f'Wrote {OUTPUT.relative_to(ROOT)}: {len(entries)} files, {len(compressed.getvalue())} bytes')


if __name__ == '__main__':
    main()
