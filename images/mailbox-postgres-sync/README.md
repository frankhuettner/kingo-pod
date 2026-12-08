# mailbox-postgres-sync: the mail service of the mail assistant

kingo-pod's mail service (plan of step 6, part 6g), from kingo 1.x's `mail/`,
which came from the n8n workshop's repository. It is kept here from now on.

The service keeps one mailbox in step with the tables of the schema
`n8n_workshop_mail` in `classroom`, and sends what a person approved in n8n.
n8n and Langflow never talk to it directly, only through PostgreSQL: the
tables, and `NOTIFY` as wake-up calls.

| | |
|---|---|
| `Dockerfile`, `mailctl`, `mailcontainer/` | the image: Alpine 3.24 with mbsync, notmuch, goimapnotify and the Python service |
| `n8n_workshop_mail.sql` | tables, triggers, functions and roles; kingo-pod applies it at each start and gives the roles their passwords. The schema belongs to the service's role, so the coding agent reads it only where kingo-pod grants it |
| `tests/` | the rules of an own mailbox, run at the build |

Two kinds of mailbox, chosen with `kp mailbox`:

- **A mailbox made for the course** (course mode): the service sends after an
  approval in n8n, only to the account's own address, its plus addresses and
  the addresses `kp mailbox` allowed. The course's case (its folder `mail-case/`)
  can be loaded into it.
- **A person's own mailbox**: the service never sends from it. Changes (read,
  star, labels, archive) and drafts wait with a reason in their row until the
  person turns their switch on with `kp mailbox`; both start off. The case never
  goes into it, and the coding agent does not read its tables.

The account (address, app password, the Maildir with its notmuch index,
mbsync's sync state) lives in the app's volume, which no backup takes: the
mailbox at the provider is the source. Restore it whole or not at all: a
Maildir without its sync state uploads every mail a second time.

Rules the service keeps: nothing goes out without an approval in n8n, and no
row is ever sent twice automatically. Approvals older than 24 hours expire.

## Licence

Teaching software, under the licence of kingo-pod (MIT): it comes "as is",
without warranty of any kind. The rules above make mistakes unlikely; they
are no guarantee.

The image is built on Alpine Linux and holds other people's programs under
their own licences: isync (mbsync), notmuch and goimapnotify
(GPL-3.0-or-later), py3-psycopg (LGPL-2.0-or-later), Python (PSF-2.0), libpq
(PostgreSQL), tini (MIT), and Alpine's base (BusyBox GPL-2.0-only, musl MIT,
ca-certificates MPL-2.0 and MIT). The service runs mbsync, notmuch and
goimapnotify as programs of their own. Their sources: Alpine's build recipes
at <https://gitlab.alpinelinux.org/alpine/aports>, at the versions
`/opt/kingo-packages.txt` in the image lists, and the projects' own pages.
