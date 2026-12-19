"""Collect redistribution notices for the Go packages in one release target."""
from pathlib import Path
import subprocess
import sys


def notices(module, root):
    root = Path(root)
    if not (root / 'LICENSE').is_file():
        raise SystemExit(f'Missing LICENSE for {module}, review its redistribution terms')
    for path in sorted(root.iterdir()):
        # The SQLite driver and its dependencies ship supplemental license files.
        if path.is_file() and ('LICENSE' in path.name or path.name in ('NOTICE', 'PATENTS')):
            sys.stdout.buffer.write(f'===== {module} / {path.name} =====\n\n'.encode())
            sys.stdout.buffer.write(path.read_bytes() + b'\n\n')


# Use the same GOOS, GOARCH and CGO_ENABLED as the binary. Test-only dependencies
# in go.sum are excluded. Never include the local module cache path in the output.
goroot = subprocess.check_output(['go', 'env', 'GOROOT'], text=True).strip()
notices('Go runtime and standard library', goroot)
template = '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}'
modules = subprocess.check_output(
    ['go', 'list', '-mod=readonly', '-deps', '-f', template, sys.argv[1]], text=True)
for entry in sorted(set(modules.splitlines())):
    module, version, directory = entry.split(' ', 2)
    notices(f'{module} {version}', directory)
