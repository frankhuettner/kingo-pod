# The variant ml of Jupyter (plan of step 6, part 6m; Frank, 5 Dec, for a
# colleague's first neural network on MNIST: "Beide Images mit uv",
# "Varianten einer App"): Python from its official image, the packages by
# uv.lock, TensorFlow with Keras and the MNIST data, so that the network
# trains without the internet, and jupyter-mcp for the agent. No conda,
# no Julia, no Ipopt (those are in jupyter). A course chooses it with
# [apps] variants = { jupyter = "ml" }; the app stays Jupyter.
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
# The packages are jovyan's, so that %pip install works.
RUN useradd --create-home --uid 1000 --gid 100 --shell /bin/bash jovyan
COPY --from=venv --chown=1000:100 /opt/venv /opt/venv
ENV PATH=/opt/venv/bin:$PATH VIRTUAL_ENV=/opt/venv SHELL=/bin/bash HOME=/home/jovyan
USER 1000:100
WORKDIR /home/jovyan
RUN mkdir -p work .keras/datasets

# MNIST where Keras looks for it (~/.keras/datasets), by the hash Keras
# itself checks (keras/src/datasets/mnist.py): mnist.load_data() then
# downloads nothing. Yann LeCun and Corinna Cortes, CC BY-SA 3.0.
ADD --chown=1000:100 --checksum=sha256:731c5ac602752760c8e48fbffcf8c3b850d9dc2a2aedcf2cc48468fc17b673d1 \
    https://storage.googleapis.com/tensorflow/tf-keras-datasets/mnist.npz /home/jovyan/.keras/datasets/mnist.npz

# jupyter-mcp-server 2.2.6 loses the output of code it sends to a kernel it
# has just started (patch-mcp.py says why). A late layer, so the layers
# above stay cached and a laptop downloads only this one again.
COPY --chown=1000:100 patch-mcp.py /tmp/kingo-patch-mcp.py
RUN python /tmp/kingo-patch-mcp.py && rm -f /tmp/kingo-patch-mcp.py

# The build fails here, not in a student's notebook, when the network does
# not train as in the notebook or jupyter-mcp is not in Jupyter; it prints
# the memory the network took.
COPY --chown=1000:100 check.py /tmp/kingo-check.py
RUN python /tmp/kingo-check.py \
 && jupyter server extension list 2>&1 | tee /tmp/kingo-extensions.txt \
 && grep -q 'jupyter_mcp_server.*enabled' /tmp/kingo-extensions.txt \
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
