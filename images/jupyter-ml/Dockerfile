# The variant ml of Jupyter (plan of step 6, part 6m; Frank, 5 Dec, for a
# colleague's first neural network on MNIST: "Beide Images mit uv",
# "Varianten einer App"): Python from its official image, the packages by
# uv.lock, TensorFlow with Keras and the MNIST data, so that the network
# trains without the internet, and jupyter-mcp for the agent. No conda,
# no Julia, no Ipopt (those are in jupyter). A course chooses it with
# [apps] variants = { jupyter = "ml" }; the app stays Jupyter.
#
# The build needs the build context "shared" (images/shared, for the patch
# of jupyter-mcp): docker buildx build --build-context shared=images/shared
# images/jupyter-ml
FROM ghcr.io/astral-sh/uv:0.13.13@sha256:b22461f453ec935bce4a4c3f81f6a0b108868936a28d19ba268187a561bb27af AS uv

# The packages into /opt/venv, each by version and hash (uv.lock), no
# resolving; then pip check, with nothing excused.
FROM python:3.14-slim-trixie@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604 AS venv
COPY --from=uv /uv /usr/local/bin/uv
ENV UV_PROJECT_ENVIRONMENT=/opt/venv UV_PYTHON=/usr/local/bin/python3.14 \
    UV_PYTHON_DOWNLOADS=never UV_COMPILE_BYTECODE=1 UV_LINK_MODE=copy UV_NO_CACHE=1
COPY pyproject.toml uv.lock /tmp/kingo/
RUN cd /tmp/kingo \
 && uv sync --locked --no-install-project \
 && uv pip check --python /opt/venv/bin/python

FROM python:3.14-slim-trixie@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604

# tini as the first process (Jupyter's kernels are its children), time
# zones for TZ, and what "Save and Export Notebook As PDF" needs, as in
# Jupyter's official images: pandoc and XeTeX.
RUN apt-get update \
 && apt-get install -y --no-install-recommends tini tzdata pandoc \
      texlive-xetex texlive-fonts-recommended texlive-plain-generic \
 && rm -rf /var/lib/apt/lists/*

# jovyan, 1000:100, as in Jupyter's official images: kingo-pod maps the
# student to it (App.KeepID), and the notebooks are in /home/jovyan/work.
RUN useradd --create-home --uid 1000 --gid 100 --shell /bin/bash jovyan \
 && mkdir -p /home/jovyan/work /home/jovyan/.keras/datasets \
 && chown -R 1000:100 /home/jovyan

# MNIST where Keras looks for it (~/.keras/datasets), by the hash Keras
# itself checks (keras/src/datasets/mnist.py): mnist.load_data() then
# downloads nothing. Yann LeCun and Corinna Cortes, CC BY-SA 3.0. Before the
# packages, so that a change to them does not ship it again.
ADD --chown=1000:100 --checksum=sha256:731c5ac602752760c8e48fbffcf8c3b850d9dc2a2aedcf2cc48468fc17b673d1 \
    https://storage.googleapis.com/tensorflow/tf-keras-datasets/mnist.npz /home/jovyan/.keras/datasets/mnist.npz

# The packages are jovyan's, so that %pip install works. --link: a layer of
# its own, the same whatever changed before it.
COPY --link --from=venv --chown=1000:100 /opt/venv /opt/venv
ENV PATH=/opt/venv/bin:$PATH VIRTUAL_ENV=/opt/venv SHELL=/bin/bash HOME=/home/jovyan
USER 1000:100
WORKDIR /home/jovyan
# matplotlib's font cache made now, not at a student's first plot
RUN MPLBACKEND=Agg python -c 'import matplotlib.pyplot'

# jupyter-mcp-server 2.2.6 loses the output of code it sends to a kernel;
# patched as jovyan, in a layer of its own near the end, so that a change to
# the patch costs a laptop this small layer (images/shared/patch-mcp.py says
# why).
RUN --mount=type=bind,from=shared,source=patch-mcp.py,target=/mnt/kingo/patch-mcp.py \
    python /mnt/kingo/patch-mcp.py

# The build fails here, not in a student's notebook, when the network does
# not train as in the notebook, jupyter-mcp is not in Jupyter or not
# patched, or the venv is not jovyan's; it prints the memory the network
# took.
RUN --mount=type=bind,source=check.py,target=/mnt/kingo/check.py \
    python /mnt/kingo/check.py \
 && jupyter server extension list 2>&1 | tee /tmp/kingo-extensions.txt \
 && grep -q 'jupyter_mcp_server.*enabled' /tmp/kingo-extensions.txt \
 && python -c 'import jupyter_mcp_server.utils as u; assert u._kingo_ready.__name__ in u.execute_code_local.__code__.co_names' \
 && { [ "$(stat -c %u:%g /opt/venv)" = 1000:100 ] || { stat -c '%n %u:%g' /opt/venv >&2; exit 1; }; } \
 && jupyter kernelspec list \
 && rm -f /tmp/kingo-*

# Jupyter on the app's port (App.Port of jupyter in internal/apps/apps.go),
# for everyone in the container's network; the token comes from
# JUPYTER_TOKEN.
EXPOSE 8888
ENTRYPOINT ["tini", "-g", "--"]
CMD ["jupyter", "lab", "--ServerApp.ip=0.0.0.0", "--ServerApp.port=8888", "--ServerApp.open_browser=False", "--ServerApp.root_dir=/home/jovyan"]

LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Jupyter with TensorFlow, MNIST and jupyter-mcp, for kingo-pod"
