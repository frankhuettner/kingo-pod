# Langflow with the packages the course uses inside its components (plan
# of step 6, part 6c): the official image of the version kingo-pod runs,
# plus ragas, statsmodels, nemoguardrails and the component Qdrant.

# scikit-network, which ragas needs to make a test set (Leiden, in
# ragas.testset.graph), has no wheel for Python 3.14: this stage builds one
# from its source, checked by its hash, with a C++ compiler, Python's
# headers and Cython (build.txt). The image is Red Hat's UBI 10 minimal,
# with microdnf and Python 3.14 as a system package (its history on
# Docker Hub; the first try with apt-get found none). Only the wheel goes
# on (part 6l; Frank, 5 Dec: "im zweifel flexibler").
FROM docker.io/langflowai/langflow:1.13.2@sha256:4cfba8c49c4dba081964f9096bc8b9169f99f7c720000a9563a2fd1296a35e9f AS sknetwork
USER root
RUN microdnf install -y --setopt=install_weak_deps=0 gcc-c++ python3.14-devel && microdnf clean all
ADD --checksum=sha256:ae2149d9a280fdc4bbadd5f8a7b17c8af61c054bc3f834792bc61483e6783c12 \
    https://files.pythonhosted.org/packages/source/s/scikit-network/scikit_network-0.33.5.tar.gz /tmp/kingo/
COPY build.txt /tmp/kingo/build.txt
RUN py=/app/.venv/bin/python; cd /tmp/kingo \
 && uv pip install --no-cache --require-hashes --no-deps --python "$py" -r build.txt \
 && uv build --wheel --no-build-isolation --python "$py" --out-dir /wheels scikit_network-0.33.5.tar.gz \
 && ls -l /wheels

FROM docker.io/langflowai/langflow:1.13.2@sha256:4cfba8c49c4dba081964f9096bc8b9169f99f7c720000a9563a2fd1296a35e9f

USER root
# scikit-network's C++ uses OpenMP: its runtime library, from the image's
# own UBI 10 (a no-op where it is there already).
RUN microdnf install -y --setopt=install_weak_deps=0 libgomp && microdnf clean all
# Only what the image lacks, each by version and hash, no resolving here
# (requirements.txt, made against base.txt): a new build cannot fetch other
# versions, and what the image holds stays as it is. pip check then makes
# sure that the two fit together: no complaint that the image did not have
# before, but for one on purpose (see requirements.txt): NeMo Guardrails
# says Python <3.14. scikit-network comes as the wheel of the first stage,
# mounted for the install only: it adds no layer of its own.
COPY requirements.txt /tmp/kingo/requirements.txt
RUN --mount=type=bind,from=sknetwork,source=/wheels,target=/mnt/kingo-wheels \
    py=/app/.venv/bin/python; cd /tmp/kingo \
 && (uv pip check --python "$py" 2>&1 || true) | grep requires | sort > before.txt \
 && uv pip install --no-cache --compile-bytecode --require-hashes --no-deps \
        --python "$py" -r requirements.txt \
 && uv pip install --no-cache --compile-bytecode --no-deps --python "$py" /mnt/kingo-wheels/scikit_network-0.33.5-*.whl \
 && (uv pip check --python "$py" 2>&1 || true) | grep requires \
        | grep -v -e '`nemoguardrails` requires Python' | sort > after.txt \
 && echo "pip check, the image alone:" && cat before.txt \
 && echo "pip check, new:" && ! comm -13 before.txt after.txt | grep . \
 && cd / && rm -rf /tmp/kingo

# The build fails here, not in a student's flow, when a package does not
# import.
COPY check.py /tmp/kingo-check.py
RUN /app/.venv/bin/python /tmp/kingo-check.py && rm /tmp/kingo-check.py

USER user
LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Langflow with the packages of kingo-pod's courses"
