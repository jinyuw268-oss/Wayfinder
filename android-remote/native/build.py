"""Build the Android enrollment bridge from the same pinned module as OpenWrt."""
import base64
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import shutil
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
PROTO = ROOT
NDK = '23.1.7779620'
GO = 'go1.27.3'
KSF = "github.com/bytemare/ksf"
VERSION = "v0.5.0"
PIN = "h1:XIckFHFuuN5WORCU1zsfTjfgmth1HU9BGnJj7KD13I0="
SOURCE = "62d51772957ffe3aa866cb4b1aad281bda6bd50f3e454f7d39a1250c110d1662"
ABIS = {
    "arm64-v8a": ("arm64", "aarch64-linux-android29", "AArch64"),
    "x86_64": ("amd64", "x86_64-linux-android29", "X86-64"),
    "armeabi-v7a": ("arm", "armv7a-linux-androideabi29", "ARM"),
    "x86": ("386", "i686-linux-android29", "80386"),
}

def checked(ok, reason):
    if not ok:
        raise RuntimeError(reason)

def output(env, *cmd):
    return subprocess.check_output(cmd, cwd=PROTO, env=env, text=True, encoding="utf-8")

def use_32bit_diagnostics(tmp, env):
    # Only 32-bit targets need this compile-time fix for the diagnostic constants.
    ref = f"{KSF}@{VERSION}"
    m = json.loads(output(env, "go", "mod", "download", "-json", ref))
    pins = (PROTO / "go.sum").read_text().splitlines()
    checked(m.get("Sum") == PIN and f"{KSF} {VERSION} {PIN}" in pins, "unexpected ksf version")
    folder = tmp / "ksf"
    with zipfile.ZipFile(m["Zip"]) as archive:
        names = sorted(archive.namelist())
        checked(len(set(names)) == len(names), "duplicate module paths")
        h = hashlib.sha256()
        for name in names:
            checked(name.startswith(ref + "/") and "\\" not in name and "\n" not in name, "module path")
            h.update((hashlib.sha256(archive.read(name)).hexdigest() + "  " + name + "\n").encode())
        checked("h1:" + base64.b64encode(h.digest()).decode() == PIN, "module bytes changed")
        for name in names:
            rel = name[len(ref) + 1:]
            path = folder / rel
            checked(path.resolve().is_relative_to(folder) and path != folder, "module traversal")
            if name.endswith("/"):
                continue
            path.parent.mkdir(parents=True, exist_ok=True)
            with path.open("xb") as f:
                f.write(archive.read(name))

    src = folder / "argon2id/argon2.go"
    raw = src.read_bytes()
    checked(hashlib.sha256(raw).hexdigest() == SOURCE, "unexpected Argon2id source")
    old = b"ErrParameterValue, math.MaxUint32)"
    new = b"ErrParameterValue, uint64(math.MaxUint32))"
    lines = [s for s in raw.splitlines() if old in s]
    checked(len(lines) == 2 and all(b"return fmt.Errorf(" in s for s in lines), "unexpected diagnostics")
    src.write_bytes(raw.replace(old, new))
    output(env, "go", "mod", "edit", f"-replace={ref}=./ksf")

def notices(env, destination):
    """Package exact notices for all modules actually linked into the library."""
    goroot = Path(output(env, "go", "env", "GOROOT").strip())
    parts = [f"Go runtime {GO}\n", (goroot / "LICENSE").read_text(encoding="utf-8")]
    fmt = "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}{{end}}{{end}}"
    deps = set(output(env, "go", "list", "-mod=readonly", "-deps", "-f", fmt,
                      "./android-remote/native").splitlines())
    pins = set((PROTO / "go.sum").read_text().splitlines())
    checked(f"{KSF}@{VERSION}" in deps, "unknown dependency graph")
    for dep in sorted(deps - {""}):
        name, version = dep.split("@")
        entry = json.loads(output(env, "go", "mod", "download", "-json", dep))
        checked(f"{name} {version} {entry['Sum']}" in pins, "missing checksum")
        text = [p for p in Path(entry["Dir"]).iterdir() if p.is_file() and
                p.name.startswith(("LICENSE", "COPYING", "LICENCE", "NOTICE"))]
        checked(text, "missing module notice: " + name)
        parts += [dep] + [p.read_text(encoding="utf-8") for p in sorted(text)]
    parts.append("On 32-bit Android only, ksf v0.5.0 prints two diagnostic constants as uint64.")
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_bytes("\n\n".join(parts).encode("utf-8"))

def main():
    global PROTO
    checked(len(sys.argv) == 3, "expected JNI and assets output directories")
    jni, assets = (Path(p).resolve() for p in sys.argv[1:])
    host = {"linux": "linux-x86_64", "darwin": "darwin-x86_64", "win32": "windows-x86_64"}[sys.platform]
    sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
    ndk = Path(os.environ.get("ANDROID_NDK_HOME") or Path(sdk) / "ndk" / NDK)
    checked("Pkg.Revision = " + NDK in (ndk / "source.properties").read_text().splitlines(),
            "unexpected Android NDK version")
    tools = (ndk / "toolchains" / "llvm" / "prebuilt" / host / "bin").resolve(strict=True)
    suffix = ".exe" if os.name == "nt" else ""
    cc, readelf = (tools / (n + suffix) for n in ("clang", "llvm-readelf"))
    checked(cc.is_file() and readelf.is_file(), "missing NDK tools")
    env = os.environ.copy()
    env.update(GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOMAXPROCS="2",
               GOOS="android", CGO_ENABLED="1", PATH=str(tools) + os.pathsep + env["PATH"])
    for k in ("CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "GOARM", "GO386",
              "GOEXPERIMENT", "GOAMD64", "GOARM64", "GO_EXTLINK_ENABLED"):
        env.pop(k, None)
    checked(output(env, "go", "env", "GOVERSION").strip() == GO, "unexpected Go toolchain")
    # The isolated copy keeps paths and the verified module cache out of the
    # diagnostic-only change and keeps the build independent of any workspace.
    with tempfile.TemporaryDirectory(prefix="wayfinder-native-") as temp:
        PROTO = tmp = Path(temp).resolve(strict=True)
        sources = [ROOT / "go.mod", ROOT / "go.sum", HERE / "main.go", HERE / "bridge.c"]
        sources += [p for p in (ROOT / "internal/remote/localsetup").rglob("*.go")
                    if not p.name.endswith("_test.go")]
        for p in sources:
            target = tmp / p.relative_to(ROOT)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(p, target)
        for abi, (arch, triple, machine) in ABIS.items():
            env.update(GOARCH=arch, CC=f'"{cc}" --target={triple}')
            if abi == "arm64-v8a":
                notices(env, tmp / "notices" / "native.txt")
            if abi == "armeabi-v7a":
                use_32bit_diagnostics(tmp, env)
            lib = tmp / abi / "libwayfinder_setup.so"
            lib.parent.mkdir()
            output(env, "go", "build", "-buildvcs=false", "-mod=readonly",
                   "-p", "2", "-trimpath", "-buildmode=c-shared", "-ldflags",
                   "-s -w -extldflags=-Wl,-z,max-page-size=16384", "-o", lib, "./android-remote/native")
            meta = output(env, readelf, "-hlW", lib)
            checked(re.search(r"Machine:.*" + machine, meta, re.I), "wrong architecture")
            loads = [s.split() for s in meta.splitlines() if s.lstrip().startswith("LOAD ")]
            checked(loads and all(int(row[-1], 16) >= 16384 and "RWE" not in row and
                    (int(row[1], 16) - int(row[2], 16)) % 16384 == 0 for row in loads), "ELF alignment")
            checked(re.search(r"GNU_STACK\s+.*\sRW\s+", meta), "unexpected stack permissions")
            symbols = output(env, readelf, "--dyn-syms", "-W", lib)
            for method in ("exchange", "close"):
                checked(re.search(r"GLOBAL\s+DEFAULT\s+\d+\s+Java_org_wayfinder_remote_p0_TrustedSetupNative_"
                                  + method + r"\b", symbols), "missing JNI export")
            print(f"Verified {abi}, API 29, JNI and ELF 16 KiB", flush=True)
        for abi in ABIS:
            (jni / abi).mkdir(exist_ok=True, parents=True)
            shutil.copyfile(tmp / abi / "libwayfinder_setup.so", jni / abi / "libwayfinder_setup.so")
        (assets / "notices").mkdir(exist_ok=True, parents=True)
        shutil.copyfile(tmp / "notices" / "native.txt", assets / "notices" / "native.txt")

if __name__ == "__main__":
    main()
