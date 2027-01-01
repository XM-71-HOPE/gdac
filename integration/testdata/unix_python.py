"""CPU-only Worker lab. The two forkserver errors are expected limitations."""
import errno
import multiprocessing as mp
import os
import socket
import subprocess
import sys
import threading
from pathlib import Path


def probe(label):
    assert os.getuid() != 0
    assert os.getcwd() == os.environ["TMPDIR"] == os.environ["GDAC_TMP"]
    assert not os.getenv("CUDA_VISIBLE_DEVICES")

    def readable(name):
        try:
            with open(name, "rb") as f:
                return bool(f.read(1))
        except PermissionError:
            return False

    assert not readable("/proc/self/status")
    assert not readable("/proc/self/maps"), label
    Path(label).write_text("ok")


def launch(label, ctx):
    p = ctx.Process(target=probe, args=(label,))
    try:
        p.start()
    except OSError as exc:
        if ctx.get_start_method() != "forkserver":
            raise
        if exc.errno != errno.EACCES and "AF_UNIX path too long" not in str(exc):
            raise
        print(label, str(exc))
        return
    p.join(10)
    assert p.exitcode == 0, (label, p.exitcode)
    assert Path(label).read_text() == "ok"
    print(label, "started")
    assert ctx.get_start_method() != "forkserver", "review changed socket access"


if __name__ == "__main__":
    if len(sys.argv) > 1:
        probe("subprocess")
        sys.exit()
    print(sys.version.split()[0], "TMPDIR bytes", len(os.getcwdb()),
          "default", mp.get_start_method())
    probe("main")
    thread = threading.Thread(target=probe, args=("thread",))
    thread.start()
    thread.join()
    assert Path("thread").read_text() == "ok"
    subprocess.run([sys.executable, "-ISB", __file__, "child"], check=True)
    assert Path("subprocess").read_text() == "ok"
    print("thread and subprocess started")
    # Exercise Process directly. Queue and Pool require additional IPC.
    launch("default", mp.get_context())
    for mode in mp.get_all_start_methods():
        launch(mode, mp.get_context(mode))
    # A shorter pathname inside the same private directory removes the
    # length limit from the equation without granting any new permissions.
    with socket.socket(socket.AF_UNIX) as listener:
        try:
            listener.bind("local.sock")
        except PermissionError as exc:
            assert exc.errno == errno.EACCES
            print("short private pathname denied")
        else:
            raise AssertionError("unexpected socket creation")
    print("complete")
