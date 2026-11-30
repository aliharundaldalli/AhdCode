#!/usr/bin/env python3
"""Regenerate the in-process GUI archive from cmd/ahdgui and cmd/ahdgraphics.

The archive (internal/backend/golang/ahdruntime/guivendor/gui.tar.gz) holds:

  gui/core/*.go, gui/window/*.go            cmd/ahdgui's core and window driver
  graphics/core/*.go, graphics/window/*.go  the same for cmd/ahdgraphics
  host/*.go                                 cmd/ahdgui/host, the shared window loop
                                            (desktop and mobile entry files)
  identity/*                                cmd/ahdidentity (name and icon)
  vendor/...                                `go mod vendor` output for all of the
                                            above, at the versions cmd/ahdgui/go.mod
                                            resolves (Ebitengine, purego, x/image, ...)

Each helper's serve.go names its window driver files and its process-only
files; every other non-test file is core. Files are copied byte for byte and
the archive is deterministic (sorted names, mode 0644, zero timestamps).
TestGUIArchiveMatchesTheHelpers fails whenever a helper changes and this
script has not been re-run. It runs at development time only: `go mod vendor`
needs the Go module cache (or network), which an AhdCode build never does.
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
OUTPUT = ROOT / 'internal/backend/golang/ahdruntime/guivendor/gui.tar.gz'
HELPERS = {'gui': ROOT / 'cmd/ahdgui', 'graphics': ROOT / 'cmd/ahdgraphics'}
IDENTITY = ROOT / 'cmd/ahdidentity'
HOST = ROOT / 'cmd/ahdgui/host'


def listed(serve_text, heading):
    match = re.search(heading + r'.*?:\n//\n//\t(.*?)\n', serve_text, re.S)
    if not match:
        raise SystemExit(f'serve.go does not list its {heading.lower()}')
    return {name.strip() for name in match.group(1).split(',')}


def helper_files(helper):
    serve = (helper / 'serve.go').read_text()
    window = listed(serve, 'Window driver files')
    process = listed(serve, 'Process files')
    sources = sorted(p for p in helper.glob('*.go') if not p.name.endswith('_test.go'))
    core = [p for p in sources if p.name not in window and p.name not in process]
    return core, [p for p in sources if p.name in window]


def imports_of(paths):
    found = set()
    for path in paths:
        text = path.read_text()
        block = re.search(r'^import \((.*?)^\)', text, re.S | re.M)
        lines = block.group(1).splitlines() if block else []
        single = re.findall(r'^import (?:\w+ )?"([^"]+)"', text, re.M)
        for line in lines:
            match = re.search(r'"([^"]+)"', line)
            if match:
                found.add(match.group(1))
        found.update(single)
    return {p for p in found if '.' in p.split('/')[0]}


def vendor_tree(packages):
    gomod = (ROOT / 'cmd/ahdgui/go.mod').read_text()
    requires = re.findall(r'^\s+((?:github\.com|golang\.org)/\S+ v\S+)', gomod, re.M)
    work = Path(tempfile.mkdtemp(prefix='ahdgui-vendor-'))
    try:
        body = '\n'.join(f'\t{r}' for r in requires)
        (work / 'go.mod').write_text(f'module guivendor\n\ngo 1.26\n\nrequire (\n{body}\n)\n')
        shutil.copy(ROOT / 'cmd/ahdgui/go.sum', work / 'go.sum')
        imports = '\n'.join(f'\t_ "{p}"' for p in sorted(packages))
        (work / 'main.go').write_text(f'package main\n\nimport (\n{imports}\n)\n\nfunc main() {{}}\n')
        env = dict(os.environ, GOFLAGS='-mod=mod', GOTOOLCHAIN='local')
        subprocess.run(['go', 'mod', 'tidy'], cwd=work, env=env, check=True)
        subprocess.run(['go', 'mod', 'vendor'], cwd=work, env=env, check=True)
        files = {}
        for path in sorted((work / 'vendor').rglob('*')):
            if path.is_file():
                files[path.relative_to(work).as_posix()] = path.read_bytes()
        return files
    finally:
        shutil.rmtree(work)


def main():
    entries = {}
    sources = []
    for name, helper in HELPERS.items():
        core, window = helper_files(helper)
        for path in core:
            entries[f'{name}/core/{path.name}'] = path.read_bytes()
        for path in window:
            entries[f'{name}/window/{path.name}'] = path.read_bytes()
        sources += core + window
    host = sorted(p for p in HOST.glob('*.go') if not p.name.endswith('_test.go'))
    for path in host:
        entries[f'host/{path.name}'] = path.read_bytes()
    sources += host
    identity = sorted(p for p in IDENTITY.iterdir() if p.is_file() and p.suffix in ('.go', '.png')
                      and not p.name.endswith('_test.go'))
    for path in identity:
        entries[f'identity/{path.name}'] = path.read_bytes()
    sources += [p for p in identity if p.suffix == '.go']
    entries.update(vendor_tree(imports_of(sources)))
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
    OUTPUT.write_bytes(compressed.getvalue())
    print(f'Wrote {OUTPUT.relative_to(ROOT)}: {len(entries)} files, {len(compressed.getvalue())} bytes')


if __name__ == '__main__':
    main()
