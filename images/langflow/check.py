"""The packages of the course import in Langflow's own Python, or the build
fails here and not in a student's flow (kingo 1.5: transformers stopped
importing after a new huggingface-hub; plan of step 6, part 6c)."""

import importlib

for name in ["ragas", "ragas.metrics", "statsmodels.api", "langchain_openai", "nemoguardrails", "transformers",
             "qdrant_client", "lfx_bundles.qdrant.qdrant", "langflow"]:
    importlib.import_module(name)
    print("imports:", name)
