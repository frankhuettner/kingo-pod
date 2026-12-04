"""The packages of the course import in Langflow's own Python, or the build
fails here and not in a student's flow (kingo 1.5: transformers stopped
importing after a new huggingface-hub; plan of step 6, part 6c)."""

import importlib

for name in ["ragas", "ragas.metrics", "statsmodels.api", "langchain_openai", "nemoguardrails", "transformers",
             "qdrant_client", "lfx_bundles.qdrant.qdrant", "langflow"]:
    importlib.import_module(name)
    print("imports:", name)

# NeMo Guardrails says Python <3.14: its rails must start all the same, as
# kingo 1.x checked (no model asked, a fake one)
from langchain_core.language_models.fake import FakeListLLM  # noqa: E402
from nemoguardrails import LLMRails, RailsConfig  # noqa: E402

LLMRails(RailsConfig.from_content(yaml_content="models: []\n"), llm=FakeListLLM(responses=["Hello"]))
print("starts: LLMRails")
