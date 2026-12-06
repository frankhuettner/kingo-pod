"""jupyter-mcp-server 2.2.6 loses the printed output of code it sends to a
kernel it has just started: n8n's first execute_code after Jupyter started
answered "[No output generated]" although the code ran (CI runs 47547661583
and 47551909866). execute_code_local makes a new client, starts its
channels, sleeps 0.1 s and sends the code; a kernel that is still starting
is not listening yet, and this client's IOPub channel may connect only after
the kernel has printed.

The patch: while the kernel is still starting (the kernel manager's
execution_state is "starting" or unknown), execute_code_local waits until
the kernel answers and this client hears it (jupyter_client's
wait_for_ready, as nbclient does), within one deadline of at most 30 s that
also bounds wait_for_ready's own last read; the rest of the timeout goes to
the code. A kernel that runs already, idle or busy, gets the code as before,
after upstream's 0.1 s.

Both Jupyter images run it in their venv stage, from images/shared (the
workflow passes the folder as the build context "shared"). Any other
version, or a source that has moved, stops the build, so that a new pin
checks again whether the race is still there."""

import importlib
import importlib.metadata
import pathlib
import py_compile
import sys

MARK = "kingo-pod patch: execute_code_local waits for a kernel that is starting"

version = importlib.metadata.version("jupyter-mcp-server")
if version != "2.2.6":
    sys.exit(f"patch-mcp: jupyter-mcp-server {version}, not 2.2.6: check whether execute_code_local still loses the first output")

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
    "        timeout = max(1, int(timeout - await _kingo_wait_if_starting(lkm, client, timeout)))\n"
)
helper = f'''async def _kingo_wait_if_starting(lkm: Any, client: Any, timeout: float) -> float:
    """{MARK} (kingo-pod's
    images/shared/patch-mcp.py says why); it returns the seconds it waited."""
    if getattr(lkm, "execution_state", None) not in (None, "starting"):
        await asyncio.sleep(0.1)  # upstream's wait for the channels
        return 0.0
    limit = min(timeout, 30) if timeout and timeout > 0 else 30
    began = time.monotonic()
    await asyncio.wait_for(client.wait_for_ready(timeout=limit), limit)
    return time.monotonic() - began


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
if "_kingo_wait_if_starting" not in utils.execute_code_local.__code__.co_names or "wait_for_ready" not in utils._kingo_wait_if_starting.__code__.co_names:
    sys.exit("patch-mcp: the loaded execute_code_local does not wait")
print(MARK)
