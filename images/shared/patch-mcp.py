"""jupyter-mcp-server 2.2.6 loses the printed output of code it sends to a
kernel: n8n's first execute_code after Jupyter started answered "[No output
generated]" although the code ran (CI runs 47547661583 and 47551909866).
execute_code_local makes a new client for every call, starts its channels,
sleeps 0.1 s and sends the code. A kernel that is starting, or starting
again after a restart, is not listening yet, and the new client's IOPub
channel may connect only after the kernel has printed, on a running kernel
too.

The patch: before it sends the code, execute_code_local asks the kernel
once (kernel_info_request) and waits for the reply on shell, then for the
kernel's status for that request on this client's IOPub, at most 2 s; when
none comes, IOPub is not connected yet, and it asks again. All of it within
the caller's timeout, whose rest then goes to the code; when the kernel does
not answer in time, the call ends with upstream's "[TIMEOUT ERROR: ...]" and
the code is not sent. A busy kernel gets one request in its queue, behind
which the code would wait anyway. It replaces upstream's sleep of 0.1 s.

Both Jupyter images run it as jovyan, who owns /opt/venv, in a late layer of
their last stage, so that a change here costs a laptop that layer only. It
is mounted from images/shared (the build context "shared"). Any other
version, or a source that has moved, stops the build, so that a new pin
checks again whether the race is still there. The checks in the images and
in kingo-pod's tests look for the helper _kingo_ready among the names that
execute_code_local itself uses."""

import importlib
import importlib.metadata
import pathlib
import py_compile
import sys

version = importlib.metadata.version("jupyter-mcp-server")
if version != "2.2.6":
    sys.exit(f"patch-mcp: jupyter-mcp-server {version}, not 2.2.6: check whether execute_code_local still loses output")

import jupyter_mcp_server.utils as utils

path = pathlib.Path(utils.__file__)
text = path.read_text()

wait = (
    "        if not client.channels_running:\n"
    "            client.start_channels()\n"
    "            # Wait for channels to be ready\n"
    "            await asyncio.sleep(0.1)\n"
)
waited = (
    "        if not client.channels_running:\n"
    "            client.start_channels()\n"
    "        try:\n"
    "            timeout = max(1, int(timeout - await _kingo_ready(client, timeout)))\n"
    "        except TimeoutError as e:\n"
    "            logger.warning(f\"Code execution on kernel {kernel_id}: {e}\")\n"
    "            return [f\"[TIMEOUT ERROR: {e}]\"]\n"
)
helper = '''async def _kingo_ready(client: Any, timeout: float) -> float:
    """Wait until the kernel answers this new client and the client hears it
    on IOPub (kingo-pod's patch, its images/shared/patch-mcp.py says why);
    it returns the seconds it took, or raises TimeoutError."""
    import queue

    loop = asyncio.get_event_loop()
    began = loop.time()
    deadline = began + timeout

    def left() -> float:
        rest = deadline - loop.time()
        if rest <= 0:
            raise TimeoutError(f"the kernel did not answer within {timeout:g} seconds, so the code was not sent")
        return rest

    while True:
        asked = client.kernel_info()
        while True:
            try:
                reply = await client.get_shell_msg(timeout=left())
            except queue.Empty:
                continue
            if reply.get("parent_header", {}).get("msg_id") == asked:
                break
        heard = min(deadline, loop.time() + 2)
        while loop.time() < heard:
            try:
                msg = await client.get_iopub_msg(timeout=max(0.001, heard - loop.time()))
            except queue.Empty:
                break
            if msg.get("parent_header", {}).get("msg_id") == asked:
                return loop.time() - began
        left()


async def execute_code_local(
'''
for anchor in (wait, "async def execute_code_local(\n"):
    if text.count(anchor) != 1:
        sys.exit(f"patch-mcp: execute_code_local is not as in 2.2.6 ({anchor.strip()!r})")
text = text.replace(wait, waited).replace("async def execute_code_local(\n", helper)
path.write_text(text)
py_compile.compile(str(path), doraise=True)

# by the code Python loads, not by the text
utils = importlib.reload(utils)
if "_kingo_ready" not in utils.execute_code_local.__code__.co_names:
    sys.exit("patch-mcp: the loaded execute_code_local does not wait")
print("patch-mcp: execute_code_local waits until the kernel answers")
