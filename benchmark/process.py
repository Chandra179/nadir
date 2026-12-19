"""Run a benchmark command while sampling an existing Linux API process."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import time


def sample(pid):
    proc = Path("/proc") / str(pid)
    fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    cpu = (int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK")
    rss = int(fields[21]) * os.sysconf("SC_PAGE_SIZE")
    return fields[19], cpu, rss


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("pid", type=int)
    parser.add_argument("output", type=Path)
    parser.add_argument("command", nargs="+")
    args = parser.parse_args()
    identity, start_cpu, initial = sample(args.pid)
    started = time.monotonic()
    peak = initial
    with args.output.open("x") as f, subprocess.Popen(args.command) as process:
        try:
            while True:
                current, cpu, rss = sample(args.pid)
                if identity != current:
                    raise RuntimeError("API restarted during measurement")
                peak = max(peak, rss)
                if process.poll() is not None:
                    break
                time.sleep(.2)
        finally:
            if process.poll() is None:
                process.terminate()
        json.dump({"elapsed_s": time.monotonic() - started, "cpu_s": cpu - start_cpu,
                   "initial_rss_bytes": initial, "sampled_peak_rss_bytes": peak,
                   "final_rss_bytes": rss, "exit_code": process.returncode}, f, indent=2)
    raise SystemExit(process.returncode)


if __name__ == "__main__":
    main()
