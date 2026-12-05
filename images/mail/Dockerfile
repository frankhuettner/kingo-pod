# The mail service of kingo-pod (plan of step 6, part 6g), from kingo 1.x's
# mail/: it keeps one mailbox in step with the tables of the schema
# n8n_workshop_mail in classroom, and sends what a person approved in n8n,
# only in a course's mailbox and only to its own address. A person's own
# mailbox it never sends from; its changes and drafts wait for their
# switches, which only kp mailbox sets. The only place with the mailbox's
# password; it talks to n8n only through PostgreSQL.
# Alpine 3.24 by its digest: isync (mbsync), notmuch, goimapnotify, Python
# 3.14, psycopg; the image's own digest then holds the versions apk took.
FROM docker.io/library/alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

# py3-psycopg does not pull in libpq, which it loads only at run time; the
# import fails the build instead of the first start.
RUN apk add --no-cache isync notmuch goimapnotify python3 py3-psycopg libpq tini ca-certificates tzdata \
 && python3 -c 'import psycopg' \
 && adduser -D -H -u 1000 -h /data mailbox \
 && mkdir -p /data /opt/case \
 && chown mailbox:mailbox /data \
 && apk info -v | sort > /opt/kingo-packages.txt

COPY mailcontainer /opt/mail/mailcontainer
COPY mailctl /usr/local/bin/mailctl
# the schema, which kingo-pod applies to classroom at each start
COPY n8n_workshop_mail.sql /opt/mail/n8n_workshop_mail.sql
RUN chmod 755 /usr/local/bin/mailctl

# A fresh named volume takes the owner of /data from the image, so the
# service can write it.
ENV PYTHONPATH=/opt/mail PYTHONUNBUFFERED=1 MAIL_DATA=/data MAIL_CASE=/opt/case HOME=/data

# The build fails here, not in a student's mailbox, when a rule of the own
# mailbox breaks.
COPY tests /tmp/mail-tests
RUN python3 -m unittest discover -s /tmp/mail-tests -v \
 && mailctl --help > /dev/null \
 && rm -rf /tmp/mail-tests /opt/mail/mailcontainer/__pycache__

USER mailbox
WORKDIR /data
VOLUME /data

# tini passes SIGTERM on; the service finishes the mail it is sending, then
# stops. kingo-pod gives it longer than the SMTP timeout (30 s).
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["mailctl", "run"]

LABEL org.opencontainers.image.source="https://github.com/frankhuettner/kingo-pod" \
      org.opencontainers.image.description="The mail service of kingo-pod: a course's or a person's own mailbox in step with PostgreSQL"
