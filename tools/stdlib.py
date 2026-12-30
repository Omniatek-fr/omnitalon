"""Pack the CPython standard library as uncompressed .pyc files: stdlib.py <lib/python3.14> <stdlib.zip>."""

import py_compile
import sys
import tempfile
import zipfile
from pathlib import Path

DROPPED = set(
    "idlelib tkinter turtledemo ensurepip pydoc_data _pyrepl site-packages ctypes multiprocessing sqlite3 curses dbm "
    "wsgiref xmlrpc http email urllib venv test lib-dynload xml profiling".split()
)


def main(source: Path, target: Path) -> None:
    with tempfile.TemporaryDirectory() as scratch, zipfile.ZipFile(target, "w", zipfile.ZIP_STORED) as archive:
        # Without this empty folder, Python prints a warning at each start.
        archive.writestr(zipfile.ZipInfo("lib-dynload/"), b"")
        compiled = Path(scratch, "module.pyc")
        for path in sorted(source.rglob("*.py")):
            name = path.relative_to(source)
            if name.parts[0] in DROPPED:
                continue
            py_compile.compile(
                str(path),
                cfile=str(compiled),
                dfile=f"/lib/python3.14/{name.as_posix()}",
                doraise=True,
                # The guest never sees the .py file: nothing to compare the .pyc with.
                invalidation_mode=py_compile.PycInvalidationMode.UNCHECKED_HASH,
            )
            # A bare ZipInfo carries a fixed date: the same input gives the same archive.
            archive.writestr(zipfile.ZipInfo(f"{name.as_posix()}c"), compiled.read_bytes())


if __name__ == "__main__":
    if sys.version_info[:2] != (3, 14):
        sys.exit("Python 3.14 is required: the .pyc format depends on the version")
    main(Path(sys.argv[1]), Path(sys.argv[2]))
