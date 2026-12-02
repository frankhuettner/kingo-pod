# Throwaway probes for step 4

Plan of step 4, part 4-0: before kingo runs apps, these probes answer the
questions that could change a decision. They are not tests. They print what
they find, one line per finding (`R <probe> …`), and go on after a failure.
They run only in the CI (`kingo2-probes.yml`), whenever a push changes
them; GitHub starts a workflow by hand only from the default branch.

- `podman-setup.sh`: Podman as Ubuntu ships it (apt), rootless, without
  `podman.socket`.
- `apps.sh`: probes 1 to 4: Podman without Compose, n8n and Langflow set up
  without their pages, the roles in PostgreSQL.
- `sockets.sh`, `listen.py`, `connect.py`: probe 5: can a program in kingo's
  sandbox (kc and kcl) reach a Unix socket where Podman or Docker keep
  theirs, or use Podman?

- `listen-mac.sh`, `bind.py` (part 4c2, its own workflow
  `kingo2-probe-listen.yml`): probe D: can a Seatbelt rule keep a program in
  kingo's open sandbox (kcy) on a Mac from listening on every network card?

They go away when step 4 is built; what they found is in the Skizze.
