# Jupyter with TensorFlow (plan of step 6, part 6m; Frank, 5 Dec: "Eigene
# App jupyter-ml", for a colleague's first neural network on MNIST):
# kingo-pod's own Jupyter image, with the same Python, Julia, solvers and
# jupyter-mcp, plus TensorFlow with Keras and the MNIST data, so that the
# network trains without the internet. A course takes this app or
# jupyter, not both.
FROM ghcr.io/frankhuettner/kingo-pod-jupyter:2026-12-03-kingo1@sha256:67c605603dfbd0e398065fc3fbc04161e92226a56894f36d2be2ea362114a150

# The Python packages, each by version and hash, no resolving
# (requirements.txt, made against the Jupyter image's packages). pip
# check: no complaint that the image did not have before, but for
# TensorFlow's h5py~=3.15.1 (overrides.txt).
COPY --chown=1000:100 requirements.txt /tmp/kingo-requirements.txt
RUN (pip check 2>&1 || true) | sort > /tmp/kingo-before.txt \
 && pip install --no-cache-dir --require-hashes --no-deps -r /tmp/kingo-requirements.txt \
 && (pip check 2>&1 || true) | grep -v 'has requirement h5py~=3.15.1, but you have h5py 3.16.0' | sort > /tmp/kingo-after.txt \
 && echo "pip check, the image alone:" && cat /tmp/kingo-before.txt \
 && echo "pip check, new:" && ! comm -13 /tmp/kingo-before.txt /tmp/kingo-after.txt | grep -v '^No broken requirements found' | grep . \
 && rm /tmp/kingo-* \
 && fix-permissions "${CONDA_DIR}"

# MNIST where Keras looks for it (~/.keras/datasets), by the hash Keras
# itself checks (keras/src/datasets/mnist.py): mnist.load_data() then
# downloads nothing. Yann LeCun and Corinna Cortes, CC BY-SA 3.0.
ADD --chown=1000:100 --checksum=sha256:731c5ac602752760c8e48fbffcf8c3b850d9dc2a2aedcf2cc48468fc17b673d1 \
    https://storage.googleapis.com/tensorflow/tf-keras-datasets/mnist.npz /tmp/kingo-mnist.npz
RUN mkdir -p /home/jovyan/.keras/datasets \
 && mv /tmp/kingo-mnist.npz /home/jovyan/.keras/datasets/mnist.npz

# The build fails here, not in a student's notebook, when the network does
# not train as in the notebook; it prints the memory it took.
COPY --chown=1000:100 check.py /tmp/kingo-check.py
RUN python /tmp/kingo-check.py && rm -f /tmp/kingo-check.py /tmp/kingo-mnist.h5

LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Jupyter with Python and Julia for optimization, TensorFlow and MNIST, and jupyter-mcp, for kingo-pod"
