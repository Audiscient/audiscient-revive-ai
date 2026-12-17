"""Run bounded recovery checks with synthetic data and report only fixed labels."""
from collections import Counter
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
MATRIX = "TestRecoveryDecisions"
GROUPS = {
    "valid": ("Valid inputs accepted", "toml json_null history escaped_nul zstd sqlite"),
    "review": ("Uncertain inputs withheld", "setting_type duplicate_key unknown_event unfinished_tail empty foreign_key"),
    "defect": ("Format defects flagged and withheld", "toml_nul json_nul history_gap rollout_gap zstd_gap sqlite_page"),
}
CHECKS = {
    "TestJSONLine213SameCountsDifferentFindings": "Different decisions for identical NUL counts",
    "TestCopyCompressedOffline": "Compressed recovery from four copy locations",
    "TestApproveBoundToBytesPathFolderAndStore": "Invalidation of stale review decisions",
    "TestApproveManualBackupAndProtectedHistory": "Protection of earlier backups",
    "TestDiagnosticBoundary": "Diagnostic masking and cancellation",
}
CASES = {f"{MATRIX}/{group}/{case}" for group, (_, names) in GROUPS.items() for case in names.split()}
EXPECTED = CASES | {MATRIX, *CHECKS}


def summarize(stdout, returncode):
    """Require every named test and the package to complete successfully exactly once."""
    seen = Counter()
    for line in stdout.splitlines():
        event = json.loads(line)
        if not isinstance(event, dict) or event.get("Action") in {"fail", "skip", "build-fail"}:
            raise ValueError("A recovery check failed or was skipped.")
        if event.get("Action") == "pass":
            seen[event.get("Test", "<package>")] += 1
    if returncode or seen != Counter(EXPECTED | {"<package>"}):
        raise ValueError("Incomplete, unexpected or repeated recovery check results.")
    rows = ["## Synthetic recovery checks", "", "| Expected behavior | Passed |", "| --- | ---: |"]
    for label, names in GROUPS.values():
        n = len(names.split())
        rows.append(f"| {label} | {n}/{n} |")
    rows.append(f"| Original input bytes unchanged | {len(CASES)}/{len(CASES)} |")
    rows.extend(f"| {label} | 1/1 |" for label in CHECKS.values())
    rows.extend(["", "The preservation row reuses the same inputs. No live model or user profile was tested.", ""])
    return "\n".join(rows)


def main():
    go = shutil.which("go")
    if sys.platform != "win32" or not go:
        raise SystemExit("Use Windows x64 with Go 1.27.5 on PATH.")
    with tempfile.TemporaryDirectory(prefix="revive-check-") as temp:
        profile = Path(temp) / "profile"
        home = profile / ".codex"
        home.mkdir(parents=True)
        env = {k: v for k, v in os.environ.items() if k.upper() in {
            "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "PATH", "PROCESSOR_ARCHITECTURE",
            "NUMBER_OF_PROCESSORS", "OS", "GOROOT", "GOCACHE",
        }}
        for key in ("USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME"):
            env[key] = str(profile)
        env.update(CODEX_HOME=str(home), TEMP=temp, TMP=temp, GOWORK="off", GOENV="off",
                   GOPROXY="off", GOSUMDB="off", GOTOOLCHAIN="local", CGO_ENABLED="0",
                   GOARCH="amd64", GOOS="windows", GOTELEMETRY="off")
        pattern = "^(" + "|".join([MATRIX, *CHECKS]) + ")$"
        result = subprocess.run(
            [go, "test", "-mod=vendor", "-buildvcs=false", "-trimpath", "-count=1",
             "-json", "-run", pattern, "."], cwd=ROOT / "source", env=env,
            stdin=subprocess.DEVNULL, capture_output=True, timeout=360,
        )
        try:
            summary = summarize(result.stdout, result.returncode)
        except ValueError as exc:
            raise SystemExit(f"{exc} For local details, run go test -mod=vendor -count=1 -v -run '{pattern}' . in source.") from None
        if not home.is_dir() or any(home.iterdir()):
            raise SystemExit("The temporary Codex home changed.")
    print(summary)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as stream:
            stream.write(summary)


if __name__ == "__main__":
    main()
