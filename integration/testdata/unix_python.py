"""Plain CPython under the disposable Worker. No application patches."""
import errno
import multiprocessing as mp
import os
import socket
import subprocess
import sys
import tempfile
import threading
from pathlib import Path


def probe(label):
    assert os.getuid() >= 45101
    assert not os.environ.get("SSH_AUTH_SOCK")
    assert not os.environ.get("GDAC_CONTROLLER_SENTINEL")
    assert not os.environ.get("CUDA_VISIBLE_DEVICES")
    assert os.getcwd() == os.environ["GDAC_TMP"]
    assert os.path.samefile(os.getcwd(), tempfile.gettempdir())
    for path in ("/proc/self/status", "/proc/self/environ", "/proc/self/maps"):
        try:
            open(path, "rb").close()
        except PermissionError:
            pass
        else:
            raise AssertionError("unexpected process metadata access")
    Path(label).write_text("ok")


def launch(label, context):
    child = context.Process(target=probe, args=(label,))
    child.start()
    child.join(10)
    assert child.exitcode == 0 and Path(label).read_text() == "ok"
    print(label, "started", flush=True)


def send(queue):
    queue.put(42)


def check_ipc(context, private):
    try:
        queue = context.SimpleQueue()
    except PermissionError as exc:
        assert not private and exc.errno == errno.EACCES
        print("shared semaphore denied")
        return
    assert private
    child = context.Process(target=send, args=(queue,))
    child.start()
    child.join(10)
    assert child.exitcode == 0 and queue.get() == 42
    queue.close()
    with context.Pool(1) as pool:
        assert pool.apply_async(sum, ([41, 1],)).get(10) == 42
    print(context.get_start_method(), "queue and pool passed", flush=True)


def check_tcp():
    with socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen()
        with socket.create_connection(server.getsockname(), timeout=3) as peer:
            with server.accept()[0] as client:
                client.sendall(b"hi")
                assert peer.recv(2) == b"hi"
    print("loopback passed")


if __name__ == "__main__":
    if sys.argv[1] == "child":
        probe("subprocess")
        sys.exit()
    print(sys.version.split()[0], "TMPDIR", len(os.fsencode(tempfile.gettempdir())),
          "default", mp.get_start_method(), sys.argv[1])
    probe("main")
    check_tcp()
    thread = threading.Thread(target=probe, args=("thread",))
    thread.start()
    thread.join()
    assert Path("thread").read_text() == "ok"
    subprocess.run([sys.executable, "-ISB", __file__, "child"], check=True)
    assert Path("subprocess").read_text() == "ok"
    launch("default", mp.get_context())
    for mode in mp.get_all_start_methods():
        launch(mode, mp.get_context(mode))
    for mode in ("forkserver", "spawn"):
        check_ipc(mp.get_context(mode), sys.argv[1] == "private-shm")
    print("complete")
