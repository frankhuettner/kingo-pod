# n8n's task runners for the Code node, in their own container next to n8n
# (external mode; plan of step 6, part 6b), with Python packages for
# optimization: HiGHS, Pyomo and PuLP, and numpy, pandas and scipy.
# The version must be n8n's own (n8n Docs, "Set up task runners").
FROM docker.io/n8nio/runners:2.47.7@sha256:c6215e7626277e194e39f1dfe768fbdda718b61c759875ddb4fc9f9f21ee08ad

USER root
# Every package by version and hash (requirements.txt, made from
# requirements.in with: uv pip compile --generate-hashes), so that a new
# build cannot fetch other versions. Into the runner's own virtualenv.
COPY requirements.txt /tmp/kingo/requirements.txt
RUN uv pip install --no-cache --require-hashes \
        --python /opt/runners/task-runner-python/.venv/bin/python \
        -r /tmp/kingo/requirements.txt \
 && rm -rf /tmp/kingo

# n8n's file with what the Code node may import: these packages, a few
# modules of the standard library (no os, no subprocess, no socket), and
# what the packages import themselves.
COPY n8n-task-runners.json /etc/n8n-task-runners.json

# The build fails here, not in a student's workflow, when a solver does
# not solve.
COPY check.py /tmp/kingo-check.py
RUN /opt/runners/task-runner-python/.venv/bin/python /tmp/kingo-check.py && rm /tmp/kingo-check.py

USER runner
LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="n8n's task runners with HiGHS, Pyomo and PuLP, for kingo-pod"
