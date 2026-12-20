"""Run the Go emulator tests against python-snap7's server emulator.

python-snap7 must be importable (CI installs the commit in SNAP7_PIN). The tests that
need the emulator read its address from S7_EMULATOR and are skipped without it.
"""

import os
import pathlib
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent


def main() -> int:
    emulator = subprocess.Popen(
        [sys.executable, str(ROOT / "integration" / "emulator.py")],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        text=True,
    )
    try:
        assert emulator.stdout is not None
        line = emulator.stdout.readline().split()
        if len(line) != 2 or line[0] != "PORT":
            print("the emulator did not start", file=sys.stderr)
            return 1
        env = dict(os.environ, S7_EMULATOR=f"127.0.0.1:{line[1]}", S7_PYTHON=sys.executable)
        return subprocess.call(["go", "test", "-count=1", "-run", "Emulator", "-v", "./..."], cwd=ROOT, env=env)
    finally:
        if emulator.stdin is not None:
            emulator.stdin.close()
        emulator.wait(timeout=30)


if __name__ == "__main__":
    sys.exit(main())
