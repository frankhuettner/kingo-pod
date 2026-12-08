"""The packages of the course import in Langflow's own Python, or the build
fails here and not in a student's flow (kingo 1.5: transformers stopped
importing after a new huggingface-hub; plan of step 6, part 6c)."""

import importlib

for name in ["ragas", "ragas.metrics", "ragas.testset", "sknetwork", "statsmodels.api", "langchain_openai", "nemoguardrails", "transformers",
             "qdrant_client", "lfx_bundles.qdrant.qdrant", "langflow"]:
    importlib.import_module(name)
    print("imports:", name)

# NeMo Guardrails says Python <3.14: its rails must start all the same, as
# kingo 1.x checked (no model asked, a fake one)
from langchain_core.language_models.fake import FakeListLLM  # noqa: E402
from nemoguardrails import LLMRails, RailsConfig  # noqa: E402

LLMRails(RailsConfig.from_content(yaml_content="models: []\n"), llm=FakeListLLM(responses=["Hello"]))
print("starts: LLMRails")

# ragas makes a test set's clusters with scikit-network's Leiden, which
# kingo-pod builds for Python 3.14 (part 6l): the C++ part must run, with
# OpenMP, as ragas calls it (ragas 0.4.4, testset/graph.py)
from sknetwork.clustering import Leiden  # noqa: E402
from sknetwork.data import from_edge_list  # noqa: E402

graph = from_edge_list([("a", "b"), ("b", "c"), ("c", "a"), ("d", "e"), ("e", "f"), ("f", "d"), ("c", "d")], directed=True)
labels = Leiden(random_state=42).fit_predict(graph["adjacency"])
assert len(labels) == 6, labels
print("runs: Leiden", list(labels))
