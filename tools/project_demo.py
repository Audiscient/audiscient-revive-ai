"""Recreate the small two-commit project fixture outside the repository."""
import os
import subprocess
import tempfile
from pathlib import Path


def main():
    root = Path(tempfile.mkdtemp(prefix="Belong-Project-Demo-"))
    env = {k: v for k, v in os.environ.items() if k.upper() in {"SYSTEMROOT", "WINDIR", "PATH", "COMSPEC", "TEMP", "TMP", "PATHEXT"}}
    env.update(HOME=str(root), USERPROFILE=str(root), GIT_CONFIG_NOSYSTEM="1",
               GIT_CONFIG_GLOBAL=os.devnull, GIT_TERMINAL_PROMPT="0")

    def git(*args):
        subprocess.run(["git", "-c", "user.name=Recovery Test", "-c", "user.email=demo@example.invalid",
                        "-c", "core.hooksPath=" + os.devnull, "-c", "commit.gpgsign=false",
                        "-c", "core.autocrlf=false", *args], env=env, cwd=root, check=True, stdin=subprocess.DEVNULL)

    def write(name, data):
        p = root / name
        p.parent.mkdir(exist_ok=True, parents=True)
        p.write_bytes(data if isinstance(data, bytes) else data.encode())

    first = "from tempo import tempo_label\nprint(tempo_label(90))\n"
    second = first.replace("90", "96")
    git("init", "-q", "-b", "main")
    write("README.md", "# Synthetic recovery project\n\nThis project is intentionally damaged for Audiscient Revive AI testing. No user files.\n")
    write("src/tempo.py", 'def tempo_label(bpm):\n    return f"{bpm} BPM"\n')
    write("src/main.py", first)
    write("src/missing_helper.py", "def seconds_per_beat(bpm):\n    return 60 / bpm\n")
    git("add", "README.md", "src")
    git("commit", "-q", "-m", "Synthetic initial source snapshot")
    write("src/main.py", second)
    git("rm", "-q", "src/missing_helper.py")
    git("commit", "-qam", "Synthetic later version with removed helper")
    write("src/main.py", second.replace("96", "9\x006"))
    write("src/main.py.bak", first)
    write("notes.txt", "This part survived.\0\0\0This part also survived.\n")
    write("zero-filled.txt", bytes(128))
    write("wide-text.txt", "Valid UTF-16 text: வணக்கம்\n".encode("utf-16"))
    write("media/excluded.wav", b"RIFF"+bytes(20)+b"WAVE")
    write("node_modules/excluded.js", "// Excluded dependency fixture.\n")
    write(".env.example", "SYNTHETIC_EXCLUDED_VALUE=demo\n")
    print(root)


if __name__ == "__main__":
    main()
