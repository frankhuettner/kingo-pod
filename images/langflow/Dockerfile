# Langflow with the packages the course uses inside its components (plan
# of step 6, part 6c): the official image of the version kingo-pod runs,
# plus ragas, statsmodels, nemoguardrails and the component Qdrant.
FROM docker.io/langflowai/langflow:1.13.2@sha256:4cfba8c49c4dba081964f9096bc8b9169f99f7c720000a9563a2fd1296a35e9f

USER root
# Only what the image lacks, each by version and hash, no resolving here
# (requirements.txt, made against base.txt): a new build cannot fetch other
# versions, and what the image holds stays as it is. pip check then makes
# sure that the two fit together.
COPY requirements.txt /tmp/kingo/requirements.txt
RUN uv pip install --no-cache --compile-bytecode --require-hashes --no-deps \
        --python /app/.venv/bin/python -r /tmp/kingo/requirements.txt \
 && uv pip check --python /app/.venv/bin/python \
 && rm -rf /tmp/kingo

# The build fails here, not in a student's flow, when a package does not
# import.
COPY check.py /tmp/kingo-check.py
RUN /app/.venv/bin/python /tmp/kingo-check.py && rm /tmp/kingo-check.py

USER user
LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Langflow with the packages of kingo-pod's courses"
