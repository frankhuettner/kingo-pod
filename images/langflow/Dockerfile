# Langflow with the packages the course uses inside its components (plan
# of step 6, part 6c): the official image of the version kingo-pod runs,
# plus ragas, statsmodels, nemoguardrails and the component Qdrant.
FROM docker.io/langflowai/langflow:1.13.2@sha256:4cfba8c49c4dba081964f9096bc8b9169f99f7c720000a9563a2fd1296a35e9f

USER root
# Only what the image lacks, each by version and hash, no resolving here
# (requirements.txt, made against base.txt): a new build cannot fetch other
# versions, and what the image holds stays as it is. pip check then makes
# sure that the two fit together: no complaint that the image did not have
# before, but for two on purpose (see requirements.txt): ragas wants
# scikit-network, left out, and NeMo Guardrails says Python <3.14.
COPY requirements.txt /tmp/kingo/requirements.txt
RUN py=/app/.venv/bin/python; cd /tmp/kingo \
 && (uv pip check --python "$py" 2>&1 || true) | grep requires | sort > before.txt \
 && uv pip install --no-cache --compile-bytecode --require-hashes --no-deps \
        --python "$py" -r requirements.txt \
 && (uv pip check --python "$py" 2>&1 || true) | grep requires \
        | grep -v -e '`ragas` requires `scikit-network`' -e '`nemoguardrails` requires Python' | sort > after.txt \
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
