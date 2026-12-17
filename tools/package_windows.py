"""Make portable releases and optional offline Windows setup from a clean build, without reading user profiles."""
from pathlib import Path
import hashlib
import io
import os
import shutil
import subprocess
import tempfile
import json
import zipfile
import sys
import struct

ROOT = Path(__file__).resolve().parents[1]
PREFIX = "AudiscientReviveAI-v3.28"
FIXTURES = ROOT / "tools" / "fixtures.json"


def digest(value):
    return hashlib.sha256(value).hexdigest()


def binary(path, arch):
    content = (ROOT / path).read_bytes()
    offset = struct.unpack_from("<I", content, 60)[0]
    machine = struct.unpack_from("<H", content, offset + 4)[0]
    if content[:2] != b"MZ" or content[offset:offset+4] != b"PE\0\0" or machine != arch:
        raise ValueError("Wrong architecture for " + path)
    for expected in ("Audiscient Revive AI", "3.28.0", "Copyright © 2026 Brandon Belong"):
        if (expected+"\0").encode("utf-16le") not in content:
            raise ValueError("Missing Windows file properties in " + path)
    return content


def make_setup(files, machine):
    """Embed a fixed, verified app tree. Never use an adjacent ZIP at install time."""
    app_hash = digest(files["AudiscientReviveAI.exe"])
    layout = files.copy()
    layout["SHA256SUMS.txt"] = "".join(
        digest(files[n]) + "  " + n + "\n" for n in sorted(files)
    ).encode()
    raw = io.BytesIO()
    with zipfile.ZipFile(raw, "w") as archive:
        for path, data in sorted(layout.items()):
            info = zipfile.ZipInfo(path, (2026, 12, 16, 0, 0, 0))
            info.create_system = 0
            archive.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    payload = raw.getvalue()
    checksum = digest(payload)
    with tempfile.TemporaryDirectory(prefix="revive-setup-") as temp:
        stage = Path(temp) / "source"
        shutil.copytree(ROOT / "source", stage)
        (stage / "setup_payload.zip").write_bytes(payload)
        (stage / "setup_embed_windows.go").write_bytes((
            'package main\nimport _ "embed"\n'
            '//go:embed setup_payload.zip\nvar packageBytes []byte\n'
            'func init() {\nsetupPayload = packageBytes\n'
            f'setupDigest = "{checksum}"\nsetupApplicationHash = "{app_hash}"\n'
            '}\n'
        ).encode())
        target = Path(temp) / "Setup.exe"
        env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local",
                   CGO_ENABLED="0", GOOS="windows", GOARCH="amd64" if machine == 0x8664 else "arm64")
        flags = ["-mod=vendor", "-buildvcs=false", "-trimpath"]
        subprocess.run(["go", "build", *flags, "-ldflags", "-H=windowsgui -s -w",
                        "-o", str(target), "."], cwd=stage, env=env, check=True, timeout=240)
        result = binary(str(target), machine)
        if result.count(payload) != 1 or checksum.encode() not in result or app_hash.encode() not in result:
            raise ValueError("Embedded Windows package verification failed")
        if machine == 0x8664 and sys.platform == "win32":
            # Exercise the real embedded package inside a disposable profile.
            (stage / "installed_payload_windows_test.go").write_bytes(b"""package main
import ("testing"; "path/filepath")
func TestBuiltSetupPayload(t *testing.T) {
    base := t.TempDir()
    t.Setenv("USERPROFILE", base)
    t.Setenv("LOCALAPPDATA", filepath.Join(base, "Settings"))
    t.Setenv("CODEX_HOME", filepath.Join(base, ".codex"))
    o, err := setupChoices()
    if err != nil { t.Fatal(err) }
    o.parent, o.output = filepath.Join(base, "Programs"), filepath.Join(base, "Copies")
    exe, err := o.install(setupPayload, setupDigest)
    if err != nil { t.Fatal(err) }
    if got, _, err := digestPath(exe); err != nil || got != setupApplicationHash { t.Fatal("app mismatch") }
    if prefs, _, err := readPreferences(o.settings); err != nil || prefs.Out != o.output { t.Fatal("backup path mismatch") }
}
""")
            subprocess.run(["go", "test", *flags, "-count=1", "-run", "^TestBuiltSetupPayload$", "."],
                           cwd=stage, env=env, check=True, timeout=240)
        return result


def create(name, files):
    base = PREFIX + "-" + name
    path = ROOT / "dist" / (base + ".zip")
    manifest = "".join(digest(files[p]) + "  " + p + "\n" for p in sorted(files))
    files["SHA256SUMS.txt"] = manifest.encode()
    with zipfile.ZipFile(path, "x", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as output:
        for fn, data in sorted(files.items()):
            info = zipfile.ZipInfo(base + "/" + fn, (2026, 12, 16, 0, 0, 0))
            info.create_system = 0
            output.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
    with zipfile.ZipFile(path) as archive:
        if archive.testzip() is not None or len(archive.namelist()) != len(files):
            raise ValueError("Invalid ZIP")
        for fn, data in files.items():
            if archive.read(base + "/" + fn) != data:
                raise ValueError("Packaging mismatch for " + fn)
    return digest(path.read_bytes()) + "  " + path.name + "\n"


def main():
    dest = ROOT / "dist"
    dest.mkdir(exist_ok=True)
    if any(dest.glob(PREFIX + "*")):
        sys.exit("Existing release found. Run in a fresh build folder.")
    common = {name: (ROOT / name).read_bytes() for name in [
        "LICENSE", "THIRD_PARTY.md", "SECURITY.md", "MANUAL.txt", "TEST-RESULTS.txt",
        "LICENSES/Apache-2.0.txt", "LICENSES/Go-BSD.txt", "LICENSES/Codex-NOTICE.txt",
        "LICENSES/go-toml.txt", "LICENSES/Zstd-BSD.txt", "LICENSES/Zstd-PATENTS.txt",
    ]}
    portable = {name: (ROOT / name).read_bytes() for name in [
        "START-HERE.txt", "Try-Recovery.cmd", "Try-Find-Chats.cmd", "Launch-Safe.cmd"
    ]}
    for name, expected in json.loads(FIXTURES.read_text(encoding="utf-8")).items():
        if not name.startswith(("Demo-Recovery/", "Demo-Chats/", "Demo-Backup/", "Demo-Accuracy/")) or ".." in Path(name).parts:
            raise ValueError("Unexpected fixture path")
        path = ROOT / name
        if not path.resolve().is_relative_to(ROOT) or digest(path.read_bytes()) != expected:
            raise ValueError("Changed demo fixture " + name)
        portable[name] = path.read_bytes()
    results = []
    for name, exe, machine in [("Windows-x64", "AudiscientReviveAI.exe", 0x8664),
                               ("Windows-ARM64", "AudiscientReviveAI-ARM64.exe", 0xaa64)]:
        app = binary(exe, machine)
        if b'3.28.0.0' not in app or b'Audiscient Revive AI - Local recovery' not in app:
            raise ValueError("The Windows manifest is missing or out of date")
        bundle = {**common, **portable, "AudiscientReviveAI.exe": app}
        bundle["Setup.exe"] = make_setup(bundle, machine)
        results.append(create(name, bundle))
    tools = {name: (ROOT / name).read_bytes() for name in [
        "Launch-Diagnostic.cmd", "Run-Synthetic-Tests.cmd", "Run-Preview-Checks.cmd", "TOOLS.txt"
    ]}
    for tag, suffix, machine in [("amd64", "", 0x8664), ("arm64", "-ARM64", 0xaa64)]:
        for path in ["bin/audiscient-revive-ai-windows-" + tag + ".exe", "AudiscientReviveAI.Tests" + suffix + ".exe"]:
            tools[path] = binary(path, machine)
    results.append(create("Developer-Tools", {**common, **tools}))
    (dest / (PREFIX + "-SHA256SUMS.txt")).write_bytes("".join(results).encode())
    print("".join(results))


if __name__ == "__main__":
    main()
