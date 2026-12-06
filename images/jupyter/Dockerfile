# Jupyter for the course's optimization (plan of step 6, part 6f; part 6n,
# Frank, 5 Dec: "Beide Images mit uv"): Python from its official image,
# the packages of Jupyter's scipy-notebook and the course's by uv.lock,
# solvers for Python (Pyomo, HiGHS, PuLP, Ipopt), Julia with JuMP, HiGHS
# and Ipopt, and jupyter-mcp inside Jupyter, so that the agent works in
# the students' notebooks through Jupyter's own token. No conda.
#
# The build needs the build context "shared" (images/shared, for the patch
# of jupyter-mcp): docker buildx build --build-context shared=images/shared
# images/jupyter
FROM ghcr.io/astral-sh/uv:0.13.13@sha256:b22461f453ec935bce4a4c3f81f6a0b108868936a28d19ba268187a561bb27af AS uv

# The packages into /opt/venv, each by version and hash (uv.lock), no
# resolving. cyipopt has no wheel: it is built from its source, by its
# hash, against Debian's Ipopt. Then pip check, with nothing excused.
FROM python:3.14-slim-trixie@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604 AS venv
COPY --from=uv /uv /usr/local/bin/uv
ENV UV_PROJECT_ENVIRONMENT=/opt/venv UV_PYTHON=/usr/local/bin/python3.14 \
    UV_PYTHON_DOWNLOADS=never UV_COMPILE_BYTECODE=1 UV_LINK_MODE=copy UV_NO_CACHE=1
RUN apt-get update \
 && apt-get install -y --no-install-recommends gcc pkg-config coinor-libipopt-dev \
 && rm -rf /var/lib/apt/lists/*
COPY pyproject.toml uv.lock /tmp/kingo/
RUN cd /tmp/kingo && uv sync --locked --no-install-project
ADD --checksum=sha256:527eab917415af8808df05ab1899df12bde6e95e5c5d32644b59a69e18561471 \
    https://files.pythonhosted.org/packages/4c/7b/263178f3eb8a893e2697d7e20658c8a475520382a4288d107d49265e1ee2/cyipopt-1.7.0.tar.gz /tmp/kingo/
RUN uv pip install --python /opt/venv/bin/python --no-build-isolation --no-deps /tmp/kingo/cyipopt-1.7.0.tar.gz \
 && uv pip check --python /opt/venv/bin/python

# Julia from julialang.org, by its sha256 for each platform (versions.json)
FROM python:3.14-slim-trixie@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604 AS julia
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) arch=x64 file=x86_64 sum=c57baf178fe140926acb1a25396d482f325af9d7908d9b066d2fbc0d6639985d ;; \
      arm64) arch=aarch64 file=aarch64 sum=a602a2dfee931224fd68e47567dc672743e2fd9e80f39d84cf3c99afc9663ddd ;; \
      *) echo "no Julia for $TARGETARCH" && exit 1 ;; \
    esac \
 && python -c 'import sys, urllib.request; urllib.request.urlretrieve(sys.argv[1], "/tmp/julia.tar.gz")' \
      "https://julialang-s3.julialang.org/bin/linux/$arch/1.12/julia-1.12.4-linux-$file.tar.gz" \
 && echo "$sum  /tmp/julia.tar.gz" | sha256sum -c - \
 && mkdir -p /opt/julia \
 && tar -xzf /tmp/julia.tar.gz -C /opt/julia --strip-components=1

# Julia's packages, by the versions of Manifest.toml, in a depot every
# student shares and can add to, precompiled for the processors students
# have (as Julia's own images do), so that the first `using JuMP` is fast.
# A stage of its own: a change to Python's packages does not compile them
# again. JUPYTER=jupyter: IJulia finds Jupyter on the PATH when it runs
# (there is none in this stage, and IJulia would otherwise plan to fetch
# one with Conda.jl); its kernel is installed below, where Jupyter is.
FROM julia AS julia-depot
ENV JULIA_DEPOT_PATH=/opt/julia-depot JUPYTER=jupyter IJULIA_NODEFAULTKERNEL=1
COPY Project.toml Manifest.toml /opt/julia-depot/environments/v1.12/
RUN case "$(uname -m)" in \
      x86_64) export JULIA_CPU_TARGET="generic;sandybridge,-xsaveopt,clone_all;haswell,-rdrnd,base(1);x86-64-v4,-rdrnd,base(1)" ;; \
      aarch64) export JULIA_CPU_TARGET="generic;cortex-a57;thunderx2t99;carmel,clone_all;apple-m1,base(3);neoverse-512tvb,base(3)" ;; \
    esac \
 && /opt/julia/bin/julia -e 'using Pkg; Pkg.instantiate(); Pkg.precompile()'

FROM python:3.14-slim-trixie@sha256:f57c4c23b985d95deea5bc5249e2f9c8a512b4cc9d5d3fd31900cbd2f5f0a604

# tini as the first process (Jupyter's kernels are its children), time
# zones for TZ, Ipopt (the program for Pyomo, the library for cyipopt),
# git for jupyterlab-git, a few tools for Jupyter's terminal, and what
# "Save and Export Notebook As PDF" needs, as in Jupyter's official
# images: pandoc and XeTeX.
RUN apt-get update \
 && apt-get install -y --no-install-recommends tini tzdata coinor-ipopt \
      git less nano unzip pandoc \
      texlive-xetex texlive-fonts-recommended texlive-plain-generic \
 && rm -rf /var/lib/apt/lists/*

# jovyan, 1000:100, as in Jupyter's official images: kingo-pod maps the
# student to it (App.KeepID), and the notebooks are in /home/jovyan/work.
# The packages are jovyan's, so that %pip install works.
RUN useradd --create-home --uid 1000 --gid 100 --shell /bin/bash jovyan \
 && ln -s /opt/julia/bin/julia /usr/local/bin/julia
# --link: each copy is a layer of its own, the same whatever changed before
# it, so that a change to Python's packages does not ship Julia again.
COPY --link --from=julia /opt/julia /opt/julia
COPY --link --from=julia-depot --chown=1000:100 /opt/julia-depot /opt/julia-depot
COPY --link --from=venv --chown=1000:100 /opt/venv /opt/venv
ENV PATH=/opt/venv/bin:$PATH VIRTUAL_ENV=/opt/venv SHELL=/bin/bash HOME=/home/jovyan
USER 1000:100
WORKDIR /home/jovyan
RUN mkdir -p work \
 && MPLBACKEND=Agg python -c 'import matplotlib.pyplot'

# Julia's kernel (its packages come precompiled from the stage
# julia-depot), where Jupyter looks for everyone's. No package may compile
# again here or in the check below: the depot's compiled files stay as many.
ENV JULIA_DEPOT_PATH=/opt/julia-depot
RUN compiled() { find /opt/julia-depot/compiled -type f | wc -l; } \
 && n=$(compiled) \
 && julia -e 'using IJulia; IJulia.installkernel("Julia")' \
 && { [ "$(compiled)" = "$n" ] || { echo "Julia compiled a package again" >&2; exit 1; }; } \
 && mv /home/jovyan/.local/share/jupyter/kernels/julia* /opt/venv/share/jupyter/kernels/ \
 && rm -rf /home/jovyan/.local

# jupyter-mcp-server 2.2.6 loses the output of code it sends to a kernel;
# patched as jovyan, in a layer of its own near the end, so that a change to
# the patch costs a laptop this small layer (images/shared/patch-mcp.py says
# why).
RUN --mount=type=bind,from=shared,source=patch-mcp.py,target=/mnt/kingo/patch-mcp.py \
    python /mnt/kingo/patch-mcp.py

# The build fails here, not in a student's notebook, when a solver does
# not solve, a Julia package (IJulia too) compiles again, jupyter-mcp is not
# in Jupyter or not patched, or the venv and the depot are not jovyan's.
RUN --mount=type=bind,source=check.py,target=/mnt/kingo/check.py \
    --mount=type=bind,source=check.jl,target=/mnt/kingo/check.jl \
    python /mnt/kingo/check.py \
 && n=$(find /opt/julia-depot/compiled -type f | wc -l) \
 && julia /mnt/kingo/check.jl \
 && { [ "$(find /opt/julia-depot/compiled -type f | wc -l)" = "$n" ] || { echo "Julia compiled a package again" >&2; exit 1; }; } \
 && jupyter server extension list 2>&1 | tee /tmp/kingo-extensions.txt \
 && grep -q 'jupyter_mcp_server.*enabled' /tmp/kingo-extensions.txt \
 && python -c 'import jupyter_mcp_server.utils as u; assert u._kingo_ready.__name__ in u.execute_code_local.__code__.co_names' \
 && { [ "$(stat -c %u:%g /opt/venv /opt/julia-depot /opt/julia-depot/packages | sort -u)" = 1000:100 ] \
      || { stat -c '%n %u:%g' /opt/venv /opt/julia-depot /opt/julia-depot/packages >&2; exit 1; }; } \
 && jupyter kernelspec list \
 && rm -f /tmp/kingo-*

# Jupyter on the app's port (App.Port in internal/apps/apps.go), for
# everyone in the container's network; the token comes from JUPYTER_TOKEN.
EXPOSE 8888
ENTRYPOINT ["tini", "-g", "--"]
CMD ["jupyter", "lab", "--ServerApp.ip=0.0.0.0", "--ServerApp.port=8888", "--ServerApp.open_browser=False", "--ServerApp.root_dir=/home/jovyan"]

LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Jupyter with Python and Julia for optimization, and jupyter-mcp, for kingo-pod"
