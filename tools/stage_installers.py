"""Stage or compare only the two offline setup files from a verified build."""
from pathlib import Path
import argparse
import hashlib
import struct
import zipfile

ROOT = Path(__file__).resolve().parents[1]
PREFIX = "AudiscientReviveAI-v3.29.1"
SETUP = ROOT / "Offline-Setup"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def files():
    dist = ROOT / "dist"
    sums = dict(row.split("  ", 1)[::-1] for row in
                (dist / (PREFIX + "-SHA256SUMS.txt")).read_text(encoding="ascii").splitlines())
    result = {}
    for arch, machine in (("x64", 0x8664), ("ARM64", 0xAA64)):
        stem = PREFIX + "-Windows-" + arch
        package = dist / (stem + ".zip")
        if digest(package.read_bytes()) != sums[package.name]:
            raise ValueError("Release archive changed " + package.name)
        with zipfile.ZipFile(package) as archive:
            if archive.testzip() or archive.namelist().count(stem + "/Setup.exe") != 1:
                raise ValueError("Invalid package " + package.name)
            data = archive.read(stem + "/Setup.exe")
        pe = struct.unpack_from("<I", data, 60)[0]
        if data[:2] != b"MZ" or data[pe:pe+4] != b"PE\0\0" or struct.unpack_from("<H", data, pe+4)[0] != machine:
            raise ValueError("Wrong Windows architecture")
        result[arch + "/Setup.exe"] = data
    for name in ("Install.cmd", "START-HERE.txt"):
        result[name] = (SETUP / name).read_bytes()
    result["SHA256SUMS.txt"] = "".join(
        f"{digest(result[n])}  {n}\n" for n in sorted(result)).encode("ascii")
    return result


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--stage", action="store_true", help="Create dist/Offline-Setup in a new directory")
    args = parser.parse_args()
    expected = files()
    target = SETUP
    if args.stage:
        target = ROOT / "dist" / "Offline-Setup"
        target.mkdir()
        for name, data in expected.items():
            path = target / name
            path.parent.mkdir(exist_ok=True)
            with path.open("xb") as output:
                output.write(data)
    found = {p.relative_to(target).as_posix() for p in target.rglob("*") if p.is_file()}
    if found != set(expected):
        raise ValueError("Unexpected or missing files in Offline-Setup")
    for name, data in expected.items():
        if (target / name).read_bytes() != data:
            raise ValueError("Setup differs from the verified build " + name)
    print("Both offline installers match their Windows archives.")


if __name__ == "__main__":
    main()
