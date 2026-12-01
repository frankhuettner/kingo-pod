# Throwaway probes for step 4

Plan of step 4, part 4-0: before kingo runs apps, these probes answer the
questions that could change a decision. They are not tests. They print what
they find, one line per finding (`R <probe> …`), and go on after a failure.
They run only in the CI (`kingo2-probes.yml`), started by hand:

    gh workflow run kingo2-probes.yml -R frankhuettner/kingo-pod --ref feature/kingo-2.0

- `podman-setup.sh`: Podman as Ubuntu ships it (apt), rootless, without
  `podman.socket`.
- `apps.sh`: probes 1 to 4: Podman without Compose, n8n and Langflow set up
  without their pages, the roles in PostgreSQL.
- `sockets.sh`, `listen.py`, `connect.py`: probe 5: can a program in kingo's
  sandbox (kc and kcl) reach a Unix socket where Podman or Docker keep
  theirs, or use Podman?

They go away when step 4 is built; what they found is in the Skizze.
