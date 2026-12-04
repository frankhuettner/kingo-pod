# Images of kingo-pod

kingo-pod's own container images. The CI builds each folder here for amd64
and arm64 (`.github/workflows/kingo2-images.yml`) and pushes it to
`ghcr.io/frankhuettner/kingo-pod-<folder>`; kingo-pod loads it by the digest
of its index, which goes into `internal/apps/apps.toml` (plan of step 6,
part 6a). A folder holds its `Dockerfile`, the image's `tag` (only to show;
the digest decides), and the files the build needs. Every Python package is
pinned by version and hash.

| Folder | What it is |
|---|---|
| `n8n-runners` | n8n's task runners (`n8nio/runners`), for the Code node in its own container, with HiGHS, Pyomo, PuLP, numpy, pandas and scipy |
| `langflow` | Langflow (`langflowai/langflow`) with ragas, statsmodels, NeMo Guardrails and the component Qdrant (`lfx-bundles[qdrant]`) |

## Licences

The images hold other people's programs under their own licences. kingo-pod
gives them on free of charge, for teaching.

- `n8n-runners`: n8n's task runners are under n8n's Sustainable Use License
  (<https://github.com/n8n-io/n8n/blob/master/LICENSE.md>), which allows
  giving the software to others free of charge for non-commercial purposes.
  The added packages: HiGHS (MIT), Pyomo (BSD-3-Clause), PuLP (BSD), numpy,
  pandas and scipy (BSD-3-Clause), and what they need (pydantic: MIT;
  python-dateutil: Apache-2.0 and BSD; tzdata: Apache-2.0).
- `langflow`: Langflow is under the MIT License
  (<https://github.com/langflow-ai/langflow/blob/main/LICENSE>). The added
  packages: ragas, NeMo Guardrails, datasets, diskcache and fastembed
  (Apache-2.0); statsmodels and patsy (BSD); scikit-network (BSD);
  lfx-bundles, instructor, marshmallow, dataclasses-json, formulaic,
  interface-meta, narwhals, mmh3, py-rust-stemmers, simpleeval,
  typing-inspect, aiohttp-retry and appdirs (MIT).
