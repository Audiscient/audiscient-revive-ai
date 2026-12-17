"""Run the built Windows x64 suite and report top-level results, including skips."""
from pathlib import Path
from collections import Counter
import os
import re
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
EXPECTED = 277


def main():
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    if sys.platform != "win32":
        raise SystemExit("Run on Windows x64 after Build-Windows.cmd")
    with tempfile.TemporaryDirectory(prefix="belong-qa-") as temp:
        base = Path(temp)
        profile = base / "profile"
        codex = profile / ".codex"
        codex.mkdir(parents=True)
        env = {k: v for k, v in os.environ.items() if k.upper() in {
            "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "PATH", "PROCESSOR_ARCHITECTURE",
            "NUMBER_OF_PROCESSORS", "OS"
        }}
        for key in ("USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME",
                    "XDG_DATA_HOME", "PROGRAMFILES", "PROGRAMW6432"):
            env[key] = str(profile)
        env.update(CODEX_HOME=str(codex), TEMP=temp, TMP=temp, GIT_CONFIG_GLOBAL=os.devnull,
                   GIT_CONFIG_NOSYSTEM="1", GIT_TERMINAL_PROMPT="0")
        program = str(ROOT / "AudiscientReviveAI.Tests.exe")
        listed = subprocess.run([program, "-test.list=^Test"], cwd=base, env=env,
                                stdin=subprocess.DEVNULL, capture_output=True, text=True,
                                check=True, timeout=45).stdout.splitlines()
        expected = {name for name in listed if re.fullmatch(r"Test\w+", name)}
        if len(expected) < EXPECTED:
            raise SystemExit(f"Expected at least {EXPECTED} runnable tests, found {len(expected)}")
        result = subprocess.run(
            [str(ROOT / "AudiscientReviveAI.Tests.exe"), "-test.v", "-test.timeout=12m"],
            cwd=base, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT, encoding="utf-8", errors="replace", timeout=780,
        )
        for line in result.stdout.splitlines():
            if line.startswith(("--- FAIL:", "--- SKIP:", "panic:")):
                print(line)
        if result.returncode:
            # Preserve the fault and the top of the stack even if a native
            # crash ends with thousands of lines from idle Go workers.
            last = result.stdout.rfind("=== RUN")
            if last >= 0 and len(result.stdout) - last > 16000:
                print(result.stdout[last:last + 4000])
            print(result.stdout[-16000:])
        rows = re.findall(r"^--- (PASS|FAIL|SKIP): (Test\w+) ", result.stdout, re.M)
        counts = Counter(status for status, _ in rows)
        summary = "## Windows x64 synthetic checks\n\n| Passed | Failed | Skipped |\n|---:|---:|---:|\n"
        summary += f"| {counts['PASS']} | {counts['FAIL']} | {counts['SKIP']} |\n"
        print(summary)
        if os.getenv("GITHUB_STEP_SUMMARY"):
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as stream:
                stream.write(summary)
        recorded = {name for _, name in rows}
        missing = expected - recorded
        if missing:
            print("Missing tests", sorted(missing))
        if recorded - expected or len(rows) != len(recorded):
            raise SystemExit("Unexpected or duplicate test result")
        if result.returncode or missing or counts["FAIL"] or counts["SKIP"] or "panic:" in result.stdout:
            raise SystemExit("Incomplete or unsuccessful test run. Do not release.")


if __name__ == "__main__":
    main()
