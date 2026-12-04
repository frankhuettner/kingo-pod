# Jupyter for the course's optimization (plan of step 6, part 6f): the
# official scipy-notebook, plus solvers for Python (Pyomo, HiGHS, PuLP,
# Ipopt), Julia with JuMP, HiGHS and Ipopt, and jupyter-mcp inside Jupyter,
# so that the agent works in the students' notebooks through Jupyter's
# own token.
FROM quay.io/jupyter/scipy-notebook:2026-12-03@sha256:335e171343034e5fcd477e03dde03aad5a56d3b1c84f49d457332a605bce29c9

USER root
# Julia from julialang.org, by its sha256 for each platform (versions.json)
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) arch=x64 file=x86_64 sum=c57baf178fe140926acb1a25396d482f325af9d7908d9b066d2fbc0d6639985d ;; \
      arm64) arch=aarch64 file=aarch64 sum=a602a2dfee931224fd68e47567dc672743e2fd9e80f39d84cf3c99afc9663ddd ;; \
      *) echo "no Julia for $TARGETARCH" && exit 1 ;; \
    esac \
 && curl -fsSL -o /tmp/julia.tar.gz "https://julialang-s3.julialang.org/bin/linux/$arch/1.12/julia-1.12.4-linux-$file.tar.gz" \
 && echo "$sum  /tmp/julia.tar.gz" | sha256sum -c - \
 && mkdir -p /opt/julia /opt/julia-depot \
 && tar -xzf /tmp/julia.tar.gz -C /opt/julia --strip-components=1 \
 && rm /tmp/julia.tar.gz \
 && ln -s /opt/julia/bin/julia /usr/local/bin/julia \
 && chown "${NB_UID}:${NB_GID}" /opt/julia-depot

USER ${NB_UID}
# Ipopt and cyipopt from conda-forge, by their versions. Then the Python
# packages, each by version and hash, no resolving (requirements.txt, made
# against base.txt). pip check: no complaint that the image did not have
# before.
# (in /tmp, which everyone writes: a folder COPY or WORKDIR makes is root's)
COPY --chown=${NB_UID}:${NB_GID} requirements.txt /tmp/kingo-requirements.txt
RUN (pip check 2>&1 || true) | sort > /tmp/kingo-before.txt \
 && cat /tmp/kingo-before.txt
# Ipopt's MUMPS wants OpenBLAS built with OpenMP; the image has it built
# with pthreads (the images workflow's run 47427717717): that one change,
# not --freeze-installed. mamba lists what it changes; pip check below.
RUN mamba install --yes -c conda-forge "ipopt=3.14.20" "cyipopt=1.7.0" "libopenblas=*=*openmp*" \
 && mamba clean --all --force-pkgs-dirs --yes
RUN pip install --no-cache-dir --require-hashes --no-deps -r /tmp/kingo-requirements.txt \
 && (pip check 2>&1 || true) | sort > /tmp/kingo-after.txt \
 && echo "pip check, the image alone:" && cat /tmp/kingo-before.txt \
 && echo "pip check, new:" && ! comm -13 /tmp/kingo-before.txt /tmp/kingo-after.txt | grep -v '^No broken requirements found' | grep . \
 && rm /tmp/kingo-* \
 && fix-permissions "${CONDA_DIR}" "/home/${NB_USER}"

# Julia's packages, by the versions of Manifest.toml, in a depot every
# student shares and can add to, precompiled for the processors students
# have (as Julia's own images do), so that the first `using JuMP` is fast.
# The kernel goes where Jupyter looks for everyone's.
ENV JULIA_DEPOT_PATH=/opt/julia-depot
COPY --chown=${NB_UID}:${NB_GID} Project.toml Manifest.toml /opt/julia-depot/environments/v1.12/
RUN case "$(uname -m)" in \
      x86_64) export JULIA_CPU_TARGET="generic;sandybridge,-xsaveopt,clone_all;haswell,-rdrnd,base(1);x86-64-v4,-rdrnd,base(1)" ;; \
      aarch64) export JULIA_CPU_TARGET="generic;cortex-a57;thunderx2t99;carmel,clone_all;apple-m1,base(3);neoverse-512tvb,base(3)" ;; \
    esac \
 && julia -e 'using Pkg; Pkg.instantiate(); Pkg.precompile(); using IJulia; IJulia.installkernel("Julia")' \
 && mv "/home/${NB_USER}/.local/share/jupyter/kernels/"julia* "${CONDA_DIR}/share/jupyter/kernels/" \
 && rm -rf "/home/${NB_USER}/.local" \
 && fix-permissions /opt/julia-depot "${CONDA_DIR}/share/jupyter"

# The build fails here, not in a student's notebook, when a solver does
# not solve or jupyter-mcp is not in Jupyter.
COPY --chown=${NB_UID}:${NB_GID} check.py /tmp/kingo-check.py
COPY --chown=${NB_UID}:${NB_GID} check.jl /tmp/kingo-check.jl
RUN python /tmp/kingo-check.py \
 && julia /tmp/kingo-check.jl \
 && jupyter server extension list 2>&1 | tee /tmp/extensions.txt \
 && grep -q 'jupyter_mcp_server.*enabled' /tmp/extensions.txt \
 && jupyter kernelspec list \
 && rm /tmp/kingo-check.py /tmp/kingo-check.jl /tmp/extensions.txt

LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="Jupyter with Python and Julia for optimization, and jupyter-mcp, for kingo-pod"
