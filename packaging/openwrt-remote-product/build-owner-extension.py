"""Assemble the owner component used by both fresh installs and manual maintenance."""
import argparse
import gzip
import hashlib
import io
import json
import os
import re
import stat
import struct
import tarfile
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ARCHES = {"x86_64": 62, "aarch64": 183}
DIGEST = re.compile(r"[0-9a-f]{64}\Z")
MAX_PANEL = 96 * 1024 * 1024


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def canonical(path):
    path = Path(os.path.abspath(path))
    if path.resolve(strict=True) != path:
        raise ValueError("input path must not traverse a symbolic link")
    return path


def read_regular(path, cap):
    path = canonical(path)
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= cap:
        raise ValueError("input must be a bounded, nonempty regular file")
    with path.open("rb") as stream:
        opened = os.fstat(stream.fileno())
        if not os.path.samestat(info, opened):
            raise ValueError("input file changed")
        data = stream.read(cap + 1)
        after = os.fstat(stream.fileno())
    if len(data) != info.st_size or after.st_mtime_ns != info.st_mtime_ns:
        raise ValueError("input file changed")
    return data


def validate_panel(data, arch, expected):
    if not DIGEST.fullmatch(expected) or sha256(data) != expected:
        raise ValueError("panel SHA-256 does not match the operator-pinned build")
    if len(data) < 64 or data[:7] != b"\x7fELF\x02\x01\x01" or data[7] not in (0, 3):
        raise ValueError("expected a 64-bit little-endian Linux ELF")
    kind, machine, version, entry, phoff, _, _, ehsize, phentsize, phnum, _, _, _ = struct.unpack_from(
        "<HHIQQQIHHHHHH", data, 16
    )
    if (
        kind != 2 or machine != ARCHES[arch] or version != 1 or not entry
        or ehsize != 64 or phentsize != 56 or not 1 <= phnum <= 64
        or phoff < ehsize or phoff + phnum * phentsize > len(data)
    ):
        raise ValueError("invalid ELF header or architecture mismatch")
    executable_entry = False
    for i in range(phnum):
        typ, flags, off, address, _, fsize, msize, _ = struct.unpack_from(
            "<IIQQQQQQ", data, phoff + phentsize * i
        )
        if typ in (2, 3):
            raise ValueError("panel binary must be built without a dynamic loader")
        if off + fsize > len(data) or typ == 1 and fsize > msize:
            raise ValueError("invalid ELF segment")
        if typ == 1 and flags & 1 and address <= entry < address + fsize:
            executable_entry = True
    if not executable_entry:
        raise ValueError("ELF entry point is not in an executable segment")


def write_archive(output, files):
    output = Path(output).absolute()
    directory = canonical(output.parent)
    if "/" in output.name or not output.name.endswith(".tar.gz"):
        raise ValueError("output filename must end in .tar.gz")
    target = directory / output.name
    if target.exists() or target.is_symlink():
        raise FileExistsError("output already exists")
    fd, temp = tempfile.mkstemp(prefix=".wf-product-", dir=directory)
    try:
        with os.fdopen(fd, "wb") as raw:
            with gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0, compresslevel=6) as zipped:
                with tarfile.open(fileobj=zipped, mode="w", format=tarfile.USTAR_FORMAT) as archive:
                    directories = {
                        str(parent).replace(os.sep, "/") for name in files
                        for parent in Path(name).parents if str(parent) != "."
                    }
                    for name in sorted(directories):
                        item = tarfile.TarInfo(name)
                        item.mode, item.type = 0o755, tarfile.DIRTYPE
                        archive.addfile(item)
                    for name, (mode, contents) in sorted(files.items()):
                        item = tarfile.TarInfo(name)
                        item.mode, item.size = mode, len(contents)
                        archive.addfile(item, io.BytesIO(contents))
            raw.flush()
            os.fsync(raw.fileno())
        # Publish a completed archive atomically without replacing any file.
        os.link(temp, target)
    finally:
        os.unlink(temp)


def owner_script(web, script):
    # Bundle the same offline QR encoder as the main Web build. Pin both
    # installed inputs independently of node_modules and keep the MIT notice.
    lock = json.loads(read_regular(web / "package-lock.json", 8 << 20))
    package = lock["packages"]["node_modules/uqr"]
    if package["version"] != "0.1.3" or package["license"] != "MIT":
        raise ValueError("unexpected owner QR dependency")
    module = web / "node_modules/uqr"
    code = read_regular(module / "dist/index.cjs", 128 << 10)
    notice = read_regular(module / "LICENSE", 8 << 10)
    if (sha256(code) != "0d67cfda2d8b0451ce9a13b21ccbce94c76a2585ddcfd7b22fb37c206e441633"
            or sha256(notice) != "b39d50e24727f341a0ebdb2ab040c57efaf4076a8ad5b1d0c8c45beb975b4571"):
        raise ValueError("owner QR dependency or notice differs from the pinned distribution")
    return (b"/*! uqr 0.1.3\n" + notice + b"*/\n(function () {\n'use strict';\n"
            b"const ownerQr = {};\n(function (exports) {\n" + code + b"\n})(ownerQr);\n" + script + b"\n})();\n")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--arch", required=True, choices=("x86_64", "aarch64"))
    parser.add_argument("--ingress", required=True, type=Path)
    parser.add_argument("--ingress-sha256", required=True)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    binary = read_regular(args.ingress, MAX_PANEL)
    validate_panel(binary, args.arch, args.ingress_sha256)
    ui = HERE.parent.parent / "web/src/views/remoteAuthority"
    files = {"wayfinder-remote": (0o755, binary), "arch": (0o644, (args.arch + "\n").encode())}
    for name, source, mode in (
        ("service", HERE / "wayfinder-remote-owner.init", 0o755),
        ("defaults", HERE / "wayfinder_remote_owner.uci", 0o600),
        ("install.sh", HERE / "install-owner.sh", 0o755),
        ("onboard.sh", HERE / "onboard.sh", 0o600),
        ("owner.html", ui / "owner.html", 0o644),
        ("owner.js", ui / "owner.js", 0o644),
        ("owner.css", ui / "owner.css", 0o644),
    ):
        files[name] = (mode, read_regular(source, 512 * 1024))
    files["owner.js"] = (0o644, owner_script(HERE.parent.parent / "web", files["owner.js"][1]))
    if any(("option " + key + " '0'").encode() not in files["defaults"][1]
           for key in ("enabled", "owner_enabled", "connector_enabled")):
        raise ValueError("extension must ship disabled")
    files["SHA256SUMS"] = (0o644, "".join(
        hashlib.sha256(data).hexdigest() + "  " + name + "\n"
        for name, (_, data) in sorted(files.items())).encode())
    write_archive(args.output, files)


if __name__ == "__main__":
    main()
