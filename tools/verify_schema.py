"""Reproduce the shipped validation rules from a local upstream checkout."""
import argparse
import hashlib
import json
from pathlib import Path

COMMIT = "91a93b32ab8c5912135977df3d06accf9bd0258f"
UPSTREAM = "83cd1b248e191bb1238a42f930af1e1ccd69d0172e2c72f2cdf66d529dd1997b"
RULES = "cd17254b044218065deb06a3482570d0eb5a75de6847e4e967c73870e8b41eaf"
BUNDLED = Path(__file__).resolve().parents[1] / "source" / "config-rules.json"


def project(schema):
    # A boolean true used as a schema and an empty schema both accept any
    # instance. Keep literal booleans in constraint values unchanged.
    if schema is True:
        return {}
    if not isinstance(schema, dict):
        return schema
    result = {}
    for key, value in schema.items():
        if key in {"description", "default", "title", "$schema"}:
            continue
        if key in {"properties", "definitions"}:
            value = {k: project(v) for k, v in value.items()}
        elif key in {"oneOf", "anyOf", "allOf"}:
            value = [project(v) for v in value]
        elif isinstance(value, dict):
            value = project(value)
        if isinstance(value, float) and value.is_integer():
            value = int(value)
        result[key] = value
    return result


def digest(content):
    return hashlib.sha256(content).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("schema", type=Path, nargs="?", help="config.schema.json at " + COMMIT)
    args = parser.parse_args()
    rules = BUNDLED.read_bytes()
    if digest(rules) != RULES:
        raise SystemExit("Embedded configuration rules differ from the reviewed file")
    print("Embedded rule digest verified", RULES)
    if args.schema is None:
        return
    original = args.schema.read_bytes().replace(b"\r\n", b"\n")
    if digest(original) != UPSTREAM:
        raise SystemExit("Use the upstream schema at " + COMMIT)
    projected = json.dumps(project(json.loads(original)), separators=(",", ":"), sort_keys=True).encode()
    if projected != rules:
        raise SystemExit("Projected validation rules differ from the bundled rules")
    print("Byte-for-byte reproduction verified at", COMMIT)


if __name__ == "__main__":
    main()
