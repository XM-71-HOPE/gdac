"""Smoke test the built binaries with a real PTY and an offline uv environment."""

import fcntl
import json
import os
from pathlib import Path
import pty
import select
import signal
import socket
import struct
import subprocess
import tempfile
import termios
import time
from contextlib import ExitStack, contextmanager

BIN = Path(__file__).resolve().parents[1] / "bin"


def free_ports():
    for _ in range(100):
        with ExitStack() as stack:
            sock = stack.enter_context(socket.socket())
            sock.bind(("127.0.0.1", 0))
            base = sock.getsockname()[1]
            try:
                for offset in (1, 2):
                    stack.enter_context(socket.socket()).bind(("127.0.0.1", base + offset))
            except OSError:
                continue
            return base
    raise RuntimeError("Could not reserve three consecutive ports")


@contextmanager
def process(args, **kwargs):
    child = subprocess.Popen(args, **kwargs)
    try:
        yield child
    finally:
        if child.poll() is None:
            child.terminate()
            try:
                child.wait(timeout=10)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()


def expect(fd, token):
    data = b""
    deadline = time.monotonic() + 16
    while token not in data:
        if time.monotonic() > deadline:
            raise RuntimeError(f"Missing {token!r} in {data[-800:]!r}")
        if select.select([fd], [], [], 0.25)[0]:
            data = (data + os.read(fd, 8192))[-65536:]


def smoke(work):
    root = work / "deployment"
    env = dict(os.environ, GDAC_HOME=str(root / "client"), NO_COLOR="1")

    def cli(*args):
        return subprocess.check_output([BIN / "gdac", *args], env=env, timeout=20, text=True)

    def terminal_output(*args, color=False, term="xterm-256color", exit_code=0):
        # Keep stdin closed so help cannot prompt. Capture expected errors too.
        settings = dict(env, TERM=term)
        if color:
            settings.pop("NO_COLOR")
        with ExitStack() as streams:
            master, slave = pty.openpty()
            streams.callback(os.close, master)
            streams.callback(os.close, slave)
            fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 120, 0, 0))
            result = subprocess.run([BIN / "gdac", *args], stdin=subprocess.DEVNULL,
                                    stdout=slave, stderr=slave if exit_code else None,
                                    env=settings, timeout=10)
            data = b""
            while select.select([master], [], [], 0.05)[0]:
                data += os.read(master, 8192)
            assert result.returncode == exit_code, (args, result.returncode, data)
            return data.decode().replace("\r\n", "\n")

    assert "gdacd in the background" in terminal_output("start", "--help")
    assert "daemon.log" in terminal_output("help", "start")
    cli("init", "--dir", root, "--port", str(free_ports()), "--virtual", "16GiB")
    node = root / "nodes/local"
    env_dir = node / "inbox/python"
    env_dir.mkdir(parents=True)
    (env_dir / "gdac.toml").write_text(
        """name = "envs/python"
version = "1.0.0"
type = "environment"
runtime = "venv"

[config]
manager = "uv"

[requires.node]
os = "linux"
"""
    )
    templates = root / "client/templates"
    templates.mkdir()
    (templates / "smoke.toml").write_text(
        """name = "terminal-smoke"
description = "Verify venv output"
environment = "envs/python@1.0.0"

[requires]
ram = "1 GiB"
[requires.gpu]
vram = "1 GiB"

[commands]
start = "python -c 'import sys; assert sys.prefix != sys.base_prefix' && echo verified > outputs/result && echo smoke-log-ok"
"""
    )
    with process([BIN / "gdacd", "--dir", node]) as server, ExitStack() as stack:
        master, slave = pty.openpty()
        stack.callback(os.close, master)
        stack.callback(os.close, slave)
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 96, 0, 0))
        before = termios.tcgetattr(slave)
        with process([BIN / "gdac", "tui"], stdin=slave, stdout=slave,
                     stderr=slave, env=env) as dashboard:
            expect(master, b"Scheduler  local")
            assert server.poll() is None
            os.write(master, b"H")
            expect(master, b"LOCAL TEMPLATES")
            os.write(master, b"L")
            expect(master, b"[1 Jobs")
            os.write(master, b"\t")
            expect(master, b"[2 Nodes")
            os.write(master, b"\r")
            expect(master, b"Node actions")
            os.write(master, b"j\r")
            expect(master, b"Saved settings for local")
            assert json.loads(cli("--json", "node", "inspect", "local"))["hardware"]["backfill"]
            os.write(master, b"hl")
            expect(master, b"Node details")
            os.write(master, b"v")
            expect(master, b"Node JSON")
            os.write(master, b"h\t")
            # Election can finish before the first hardware sample. Wait for
            # the actual card before checking that this job fits its budget.
            expect(master, b"simulated")
            os.write(master, b"\t")
            expect(master, b"LOCAL TEMPLATES")
            os.write(master, b"\t")
            expect(master, b"[1 Jobs")
            cli("package", "import", env_dir, "envs/python@1.0.0")
            assert cli("template", "list").strip() == "@smoke"
            report = cli("check", "@smoke")
            assert "unverified" in report, report
            assert not (node / "work/instances").exists()
            # Delete a stray character in the template name before submitting.
            os.write(master, b"s@smokxe\x1b[D\x1b[D\x1b[3~\r")
            expect(master, b"1 succeeded")
            os.write(master, b"a")
            expect(master, b"f All")
            os.write(master, b"f")
            expect(master, b"Job filters")
            os.write(master, b"h\r")
            expect(master, b"f Closed")
            os.write(master, b"/smke\x1b[D\x1b[Do")
            expect(master, "Filter > smo▏ke".encode())
            os.write(master, b"\x1b[C")
            expect(master, "Filter > smok▏e".encode())
            os.write(master, b"\r")
            expect(master, b"Filter  smoke")
            os.write(master, b"/")
            expect(master, "Filter > smoke▏".encode())
            os.write(master, b"\x15\r")
            expect(master, b"/ search")
            os.write(master, b"l")
            expect(master, b"Job details")
            os.write(master, b"v")
            expect(master, b"Job JSON")
            os.write(master, b"\x1b")
            expect(master, b"terminal-smoke")
            # A closed job opens on View logs. Read from the real command.
            os.write(master, b"\r")
            expect(master, b"Job actions")
            os.write(master, b"\r")
            expect(master, b"smoke-log-ok")
            os.write(master, b"hh")
            expect(master, b"terminal-smoke")
            os.write(master, b"o")
            expect(master, b"GPU VRAM")
            os.write(master, b":plan --live\r")
            expect(master, b"Simulation only. No jobs will run.")
            os.write(master, b":gdac node inspect local\r")
            expect(master, b"Backfill       On")
            # The two-column node report can fit entirely on this screen.
            # Exercise End with a report guaranteed to require scrolling.
            os.write(master, b":help\r")
            expect(master, b"GDAC Dispatches All Compute")
            os.write(master, b"\x1b[F")
            expect(master, b"gdac help start")
            os.write(master, b"ho")
            expect(master, b"[1 Jobs")
            os.write(master, b"q")
            assert dashboard.wait(timeout=5) == 0
            assert termios.tcgetattr(slave) == before
        # Check direct overview launch and both directions of a phone rotation.
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 38, 0, 0))
        with process([BIN / "gdac", "tui", "--overview"], stdin=slave, stdout=slave,
                     stderr=slave, env=env) as dashboard:
            expect(master, b"simulated")
            for height, width, marker in [(24, 96, b"PLAN PEAK"), (32, 38, b"Plan %")]:
                fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", height, width, 0, 0))
                dashboard.send_signal(signal.SIGWINCH)
                expect(master, marker)
                if width == 96:
                    os.write(master, b"g\r")
                    expect(master, b"Enter restore")
                    os.write(master, b"n")
                    expect(master, b"[n Nodes]")
                    os.write(master, b"\r")
                    expect(master, b"Enter expand")
            os.write(master, b"1al")
            expect(master, b"Job details")
            os.write(master, b"q")
            assert dashboard.wait(timeout=5) == 0
            assert termios.tcgetattr(slave) == before
        deadline = time.monotonic() + 10
        job_id, = json.loads(cli("--json", "status"))["jobs"]
        while not json.loads(cli("--json", "status", job_id))["attempts"][-1]["released"]:
            if time.monotonic() > deadline:
                raise RuntimeError("Output was never released")
            time.sleep(0.1)
        cli("fetch", job_id[:8], work / "result")
        assert (work / "result/result").read_text() == "verified\n"
        # Check the same daemon through interactive, redirected and machine output.
        highlighted = terminal_output("status", color=True)
        assert "\x1b[32m1 succeeded" in highlighted, highlighted
        plain = terminal_output("status")
        assert "\x1b" not in plain and "Open jobs (0)" in plain, plain
        assert "Last 24h (1) 1 succeeded" in " ".join(plain.split()) and "terminal-smoke" not in plain, plain
        assert terminal_output("status", color=True, term="dumb") == plain
        assert json.loads(terminal_output("--json", "status", color=True))["jobs"][job_id]
        assert "Job terminal-smoke" in terminal_output("status", job_id[:8])
        assert cli("status", "--shortstat") == "1/1 online, 1 ready, 1 GPU · 0 open · 1 closed in 24h\n"
        assert cli("--json", "job", job_id[:8]) == cli("--json", "status", job_id)
        assert json.loads(cli("--json", "jobs")) == []
        closed, = json.loads(cli("--json", "jobs", "--closed"))
        assert closed["id"] == job_id and closed["closed_at"] > 0
        assert closed["state"] == "succeeded" and closed["node"] == "local"
        assert closed["spec"]["description"] == "Verify venv output"
        assert "Verify venv output" in terminal_output("job", job_id)
        assert cli("jobs", "--closed", "-s").split() == [job_id[:8], "terminal-smoke", "succeeded", "local"]
        assert cli("jobs", "--state", "succeeded", "--since", "24h", "-n", "1", "--shortstat") == "1 job  1 succeeded\n"
        assert cli("--via", "local", "jobs", "--all", "--node", "other", "-s") == ""
        assert cli("nodes", "--role", "compute", "--state", "ready", "-s").split() == ["local", "compute", "ready"]
        node_info = json.loads(cli("--json", "node", "inspect", "local"))
        assert node_info["id"] == "local" and node_info["role"] == "compute" and node_info["hardware"]["backfill"]
        assert node_info["presence"] == "online" and node_info["readiness"] == "ready" and node_info["last_seen_at"] > 0
        filtered, = json.loads(cli("--json", "nodes", "--presence", "online", "--readiness", "ready"))
        assert filtered["id"] == "local" and filtered["state"] == "ready"
        assert "virtual-0" in terminal_output("node", "inspect", "local")
        assert cli("template", "list", "--short") == "@smoke\n"
        assert "VRAM/GPU" in terminal_output("template", "list")
        assert "1 member · 1 active" in terminal_output("network", "list", "--shortstat")
        assert "envs/python@1.0.0" in terminal_output("package", "list")
        source = node / "inbox/sample"
        source.mkdir()
        (source / "data").write_text("original")
        cli("package", "link", source, "sample@1.0.0")
        assert "Verified sample@1.0.0" in terminal_output("package", "verify", "sample@1.0.0")
        (source / "data").write_text("changed")
        failure = terminal_output("package", "verify", "sample@1.0.0", exit_code=1)
        assert failure.count("Verification failed") == 1 and "manifest mismatch" in failure, failure
        assert "Instance cleanup preview" in terminal_output("node", "gc", "local")
        assert "dry run only" in terminal_output("check", "@smoke")
        assert "No jobs will run" in terminal_output("plan", "--live")
        assert "Stop the local gdacd" in terminal_output("stop", "-h")
        assert server.poll() is None
        # Leave this job queued by asking for more than the virtual GPU.
        (templates / "waiting.toml").write_text(
            'name = "waiting"\ndescription = "Template note"\n[requires]\nram = "1 GiB"\n[requires.gpu]\nvram = "32 GiB"\n'
            '[commands]\nstart = "exit 1"\n'
        )
        assert "Check override" in terminal_output("check", "@waiting", "--description=Check override", exit_code=1)
        cli("submit", "@waiting", "--description", "Run 17")
        waiting, = json.loads(cli("--json", "jobs", "--state", "queued"))
        assert waiting["spec"]["name"] == "waiting" and waiting["state"] == "queued" and "node" not in waiting
        assert waiting["spec"]["description"] == "Run 17"
        assert "requires 32 GiB VRAM per GPU, largest GPU has 16 GiB" in waiting["reason"]
        node_id, why = waiting["reason"].split(": ", 1)
        assert node_id == "local"
        expected = [node_id, *why.split()]
        for query in (("jobs",), ("job", "waiting"), ("plan", "--live")):
            rendered = terminal_output(*query)
            assert "Reason" in rendered and any(
                line.split()[-len(expected):] == expected
                for line in rendered.splitlines()
            ), rendered
            assert waiting["reason"] in cli(*query)
        assert "Template note" in cli("template", "show", "waiting")
        assert "Run 17" in cli("job", "waiting")
        cli("describe", "waiting", "")
        assert "description" not in json.loads(cli("--json", "job", "waiting"))["spec"]
        cli("describe", "waiting", "First draft")
        # The command line must inherit an explicit --dir even if GDAC_HOME
        # points elsewhere. Confirm the change through a separate CLI client.
        with process([BIN / "gdac", "--dir", root / "client", "--via", "local", "tui"],
                     stdin=slave, stdout=slave, stderr=slave,
                     env=dict(env, GDAC_HOME=str(work / "missing"))) as dashboard:
            expect(master, b"waiting")
            # At 38 columns the reason exceeds both the preview and the footer.
            os.write(master, b"lJJ ")
            expect(master, b"largest GPU has 16 GiB")
            os.write(master, b"J ")
            expect(master, "▾ Description".encode())
            os.write(master, b" ")
            expect(master, "› Description".encode())
            os.write(master, b"h")
            os.write(master, b':priority "waiting" 21\r')
            expect(master, b"Command")
            assert json.loads(cli("--json", "status", "waiting"))["priority"] == 21
            os.write(master, b":--json status waiting\r")
            expect(master, b'"name": "waiting"')
            os.write(master, b"h\r")
            expect(master, b"Job actions")
            os.write(master, b"\r42\r")
            expect(master, b"accepted")
            assert json.loads(cli("--json", "status", "waiting"))["priority"] == 42
            os.write(master, b"j\r")
            expect(master, b"accepted")
            assert json.loads(cli("--json", "status", "waiting"))["spec"]["can_preempt"] is False
            os.write(master, b"hq")
            assert dashboard.wait(timeout=5) == 0
        # This editor needs cooked terminal input. Its read must not race
        # the dashboard, and an invalid intermediate save must be editable.
        editor = work / "test editor"
        editor.write_text("""import sys, termios
from pathlib import Path
assert termios.tcgetattr(0)[3] & termios.ICANON
path = Path(sys.argv[1])
text = path.read_text()
if path.name == 'description.txt':
    assert text == 'First draft\\n'
    assert input('Description input > ') == 'edit'
    path.write_text('Second draft\\nseed 42 训练\\n')
    raise SystemExit(0)
assert '# GDAC job' in text
mode = input('Editor input > ')
if mode == 'invalid':
    text = text.replace('name = ""', 'name = "from-editor"')
elif mode == 'fix':
    assert 'from-editor' in text
    text = text.replace('start = ""', 'start = "exit 1"').replace('vram = "8 GiB"', 'vram = "32 GiB"')
elif mode == 'edit':
    text = text.replace('priority = 0', 'priority = 17')
elif mode == 'duplicate':
    text = text.replace('priority = 17', 'priority = 19')
elif mode in ('retry-cli', 'retry-tui'):
    assert 'priority = 19' in text
    text = text.replace('from-editor', mode)
else:
    raise SystemExit(2)
path.write_text(text)
""")
        # The previous dashboard can leave a final repaint in the shared PTY.
        # Only send actions after seeing the new client's own selection.
        while select.select([master], [], [], 0)[0]:
            os.read(master, 8192)
        with process([BIN / "gdac", "tui"], stdin=slave, stdout=slave, stderr=slave,
                     env=dict(env, GDAC_EDITOR=f'python3 "{editor}"')) as dashboard:
            expect(master, "› waiting".encode())
            os.write(master, b"\r")
            expect(master, b"Job actions")
            os.write(master, b"d")
            expect(master, b"Description input > ")
            os.write(master, b"edit\r")
            expect(master, b"s save")
            assert json.loads(cli("--json", "job", "waiting"))["spec"]["description"] == "First draft"
            os.write(master, b"s")
            expect(master, b"Saved description")
            assert json.loads(cli("--json", "job", "waiting"))["spec"]["description"] == "Second draft\nseed 42 训练"
            assert "waiting" in cli("jobs", "--search", "SEED 42")
            os.write(master, b"h")
            os.write(master, b"n")
            expect(master, b"Editor input > ")
            os.write(master, b"invalid\r")
            expect(master, b"commands.start is required")
            os.write(master, b"e")
            expect(master, b"Editor input > ")
            os.write(master, b"fix\r")
            expect(master, b"Job preview")
            os.write(master, b"ttraining\r")
            expect(master, b"Saved @training")
            assert len(json.loads(cli("--json", "status"))["jobs"]) == 2
            os.write(master, b":template edit training\r")
            expect(master, b"Editor input > ")
            os.write(master, b"edit\r")
            expect(master, b"Saved @training")
            assert 'priority = 17' in cli("template", "show", "training")
            os.write(master, b"4")
            expect(master, b"LOCAL TEMPLATES")
            os.write(master, b"j\r")
            expect(master, b"Job preview")
            os.write(master, b"s")
            expect(master, b"accepted")
            assert json.loads(cli("--json", "status", "from-editor"))["priority"] == 17
            # The name is valid TOML but taken in this network. Reopening
            # must keep the unsaved priority edit and leave @training alone.
            os.write(master, b":new @training\r")
            expect(master, b"Editor input > ")
            os.write(master, b"duplicate\r")
            expect(master, b"Job preview")
            os.write(master, b"s")
            expect(master, b"already")
            os.write(master, b"e")
            expect(master, b"Editor input > ")
            os.write(master, b"retry-tui\r")
            expect(master, b"Job preview")
            os.write(master, b"s")
            expect(master, b"accepted")
            assert json.loads(cli("--json", "status", "retry-tui"))["priority"] == 19
            os.write(master, b"q")
            assert dashboard.wait(timeout=5) == 0
            assert termios.tcgetattr(slave) == before
        with process([BIN / "gdac", "new", "@training"], stdin=slave, stdout=slave, stderr=slave,
                     env=dict(env, GDAC_EDITOR=f'python3 "{editor}"')) as author:
            expect(master, b"Editor input > ")
            os.write(master, b"duplicate\r")
            expect(master, b"[s] Submit")
            os.write(master, b"s\r")
            expect(master, b"[e] Edit again")
            os.write(master, b"e\r")
            expect(master, b"Editor input > ")
            os.write(master, b"retry-cli\r")
            expect(master, b"[s] Submit")
            os.write(master, b"s\r")
            assert author.wait(timeout=5) == 0
        assert json.loads(cli("--json", "status", "retry-cli"))["priority"] == 19
        cli("describe", "retry-cli", "First draft")
        with process([BIN / "gdac", "describe", "retry-cli"], stdin=slave, stdout=slave, stderr=slave,
                     env=dict(env, GDAC_EDITOR=f'python3 "{editor}"')) as author:
            expect(master, b"Description input > ")
            os.write(master, b"edit\r")
            expect(master, b"[s] Save")
            assert json.loads(cli("--json", "job", "retry-cli"))["spec"]["description"] == "First draft"
            os.write(master, b"s\r")
            assert author.wait(timeout=5) == 0
        assert json.loads(cli("--json", "job", "retry-cli"))["spec"]["description"] == "Second draft\nseed 42 训练"
        assert 'priority = 17' in cli("template", "show", "training")
        assert len(json.loads(cli("--json", "status"))["jobs"]) == 5
        # A second device keeps the same open dashboard as its access changes.
        invite = work / "observer.invite"
        cli("network", "invite", "--id", "observer", "--host", "127.0.0.1", "--port",
            str(free_ports()), "--access", "operator", "--out", invite)
        cli("network", "join", "--dir", work / "observer", invite)
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 24, 120, 0, 0))
        while select.select([master], [], [], 0)[0]:
            os.read(master, 8192)
        with process([BIN / "gdac", "--dir", work / "observer/client", "tui"],
                     stdin=slave, stdout=slave, stderr=slave, env=env) as dashboard:
            expect(master, b"Scheduler  local")
            os.write(master, b":network recover PLACEHOLDER\r")
            expect(master, b"usage: gdac network recover")
            # Rejected commands are still available in this session.
            os.write(master, b":\x1b[A")
            expect(master, ":network recover PLACEHOLDER▏".encode())
            os.write(master, b"\x15help network recover\r")
            expect(master, b"Never pass a code")
            os.write(master, b":network invite --id lab --role voter --host 127.0.0.1 --out x\r")
            expect(master, b"--trust-voter required")
            os.write(master, b" --trust-voter\r")
            expect(master, b"Full network control")
            os.write(master, b"\x1b")
            expect(master, b"+ priority")
            initial = json.loads(cli("--json", "job", "waiting"))["priority"]
            os.write(master, b"+123")
            expect(master, b"Enter save")
            cli("network", "access", "observer", "viewer")
            expect(master, b"Viewer")
            os.write(master, b"\r")
            expect(master, b"Viewer: read-only")
            os.write(master, b":nodes --presence online\r")
            expect(master, b"Presence")
            cli("network", "access", "observer", "none")
            expect(master, b"Access denied")
            cli("network", "access", "observer", "operator")
            expect(master, b"+ priority")
            assert json.loads(cli("--json", "job", "waiting"))["priority"] == initial
            os.write(master, b"q")
            assert dashboard.wait(timeout=5) == 0
            assert termios.tcgetattr(slave) == before
        # Use the same client and separate worker state. A new worker version
        # requires consent even from the original administrator.
        invite = work / "rent.invite"
        cli("network", "invite", "--id", "rent", "--role", "worker", "--virtual", "16GiB",
            "--port", str(free_ports()), "--out", invite)
        cli("network", "join", "--dir", work / "rent", "--my-host", "127.0.0.1", invite)
        worker = work / "rent/nodes/rent"
        source = worker / "inbox/books"
        source.mkdir(parents=True)
        (source / "sample").write_text("demo")
        with process([BIN / "gdacd", "--dir", worker]):
            deadline = time.monotonic() + 15
            while "rent" not in cli("nodes", "--presence", "online", "-s").split():
                if time.monotonic() > deadline:
                    raise RuntimeError("Worker never registered")
                time.sleep(0.2)
            ref = "worker/books@1.0.0"
            args = ["package", "link", str(source), ref, "--node", "rent"]
            with process([BIN / "gdac", *args], stdin=slave, stdout=slave,
                         stderr=slave, env=env) as prompt:
                expect(master, b"Publish this version? [y/N]")
                os.write(master, b"\r")
                assert prompt.wait(timeout=5) == 1
            assert ref not in cli("package", "list")
            with process([BIN / "gdac", "tui"], stdin=slave, stdout=slave,
                         stderr=slave, env=env) as dashboard:
                expect(master, b"Scheduler  local")
                os.write(master, (":" + " ".join(args) + "\r").encode())
                expect(master, b"y publish")
                assert ref not in cli("package", "list")
                os.write(master, b"y")
                expect(master, b"Linked worker/books@1.0.0")
                # The unchanged dashboard footer may not be repainted.
                os.write(master, b"\rq")
                assert dashboard.wait(timeout=5) == 0
            cli("package", "verify", ref, "--node", "rent")
        print("Passed worker CLI default refusal and TUI digest confirmation")
        deadline = time.monotonic() + 25
        while "rent" not in cli("nodes", "--presence", "offline", "-s").split():
            if time.monotonic() > deadline:
                raise RuntimeError("Worker registration never expired")
            time.sleep(0.2)
        with process([BIN / "gdac", "tui"], stdin=slave, stdout=slave,
                     stderr=slave, env=env) as dashboard:
            expect(master, b"Scheduler  local")
            os.write(master, b":network forget rent --yes\r")
            expect(master, b"Type forget")
            os.write(master, b"yes\r")
            expect(master, b"Confirmation did not match")
            assert ref in cli("package", "list", "--node", "rent")
            os.write(master, b"forget\r")
            expect(master, b"Forgot rent (removed)")
            os.write(master, b"\rq")
            assert dashboard.wait(timeout=5) == 0
        assert ref not in cli("package", "list", "--node", "rent")
        assert json.loads(cli("--json", "package", "inspect", ref))["versions"][ref]["digest"]
        assert (source / "sample").read_text() == "demo"
        print("Passed offline Worker forget confirmation and retained package identity")
        print("Passed PTY, editor handoff, job descriptions, templates, dry run, private venv, outputs and live access changes")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        smoke(Path(directory))
