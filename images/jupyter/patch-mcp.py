"""jupyter-mcp-server 2.2.6 loses the printed output of code it sends to a
kernel it has just started: execute_code_local sends the code before the
kernel is ready and before its own client's IOPub channel is connected, so
the call answers "[No output generated]" although the code ran (CI run
47547661583: n8n's first execute_code after Jupyter started). The client now
waits for the kernel first, as jupyter_client's wait_for_ready and nbclient
do. Any other version, or a source that has moved, stops the build, so that
a new pin checks again whether the race is still there."""
import importlib.metadata
import inspect
import pathlib
import py_compile
import sys

version = importlib.metadata.version("jupyter-mcp-server")
if version != "2.2.6":
    sys.exit(f"patch-mcp: jupyter-mcp-server {version}, not 2.2.6: check whether execute_code_local still loses the first output")

import jupyter_mcp_server.utils as utils

path = pathlib.Path(utils.__file__)
text = path.read_text()
anchor = "            await asyncio.sleep(0.1)\n\n        # Fire before-execute hook\n"
if text.count(anchor) != 1:
    sys.exit("patch-mcp: execute_code_local is not as in 2.2.6")
text = text.replace(anchor, anchor.replace("\n\n", "\n\n        await client.wait_for_ready(timeout=timeout)\n\n", 1))
path.write_text(text)
py_compile.compile(str(path), doraise=True)

import importlib

importlib.reload(utils)
if "await client.wait_for_ready(timeout=timeout)" not in inspect.getsource(utils.execute_code_local):
    sys.exit("patch-mcp: the patch is not in execute_code_local")
print("patch-mcp: execute_code_local waits for the kernel")
