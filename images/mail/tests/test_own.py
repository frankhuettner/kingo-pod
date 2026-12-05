"""The rules of kingo-pod 2.0 for a person's own mailbox (plan of step 6, part 6g): it never sends, and
changes and drafts wait while their switch is off. Run at the image's build."""

import tempfile
import unittest
from contextlib import nullcontext

from mailcontainer import case, changes, outbox, settings


class FakeConn:
    """Records each statement; SELECTs give rows."""

    def __init__(self, rows=None):
        self.sql, self.rows = [], rows or []

    def execute(self, query, params=()):
        self.sql.append((" ".join(query.split()), params))
        return FakeCursor(self.rows)

    def transaction(self):
        return nullcontext()


class FakeCursor:
    rowcount = 1

    def __init__(self, rows):
        self.rows = rows

    def fetchall(self):
        return self.rows

    def fetchone(self):
        return None


def config(**kw):
    return settings.Config(address="me@example.org", imap_host="imap.example.org", smtp_host="smtp.example.org",
                           folders={"inbox": "INBOX", "sent": "Sent", "drafts": "Drafts", "archive": "Archive"}, **kw)


ROW = {"id": 7, "mode": "send", "to_addrs": ["boss@example.com"], "cc_addrs": [], "subject": "Hi",
       "body": "Hello", "in_reply_to": None, "error": None}


def said(conn, text):
    return any(text in str(params) for _, params in conn.sql)


class OwnMailbox(unittest.TestCase):
    def test_never_sends(self):
        conn, sent, res = FakeConn(), [], outbox.Result()
        outbox._send(conn, config(own=True, course_mode=False), None, None, dict(ROW), res, lambda *a: sent.append(a))
        self.assertEqual(sent, [])
        self.assertEqual(res.failed, 1)
        self.assertTrue(said(conn, outbox.OWN_NEVER_SENDS), conn.sql)

    def test_never_sends_to_itself_either(self):
        conn, sent, res = FakeConn(), [], outbox.Result()
        outbox._send(conn, config(own=True, course_mode=False), None, None, {**ROW, "to_addrs": ["me@example.org"]},
                     res, lambda *a: sent.append(a))
        self.assertEqual((sent, res.failed), ([], 1))

    def test_course_mode_refuses_a_stranger(self):
        conn, sent, res = FakeConn(), [], outbox.Result()
        with tempfile.TemporaryDirectory() as d:
            paths = settings.Paths(d)
            settings.save(paths, config())
            outbox._send(conn, config(), None, paths, dict(ROW), res, lambda *a: sent.append(a))
        self.assertEqual((sent, res.failed), ([], 1))
        self.assertTrue(said(conn, "course mode: not an allowed address: boss@example.com"), conn.sql)

    def test_a_switch_to_an_own_mailbox_during_a_pass(self):
        """The pass began with the course's config; kp mailbox switched to an own mailbox meanwhile (CI run
        47512573230): the next mail is not sent, also to the own address, which course mode allows."""
        conn, sent, res = FakeConn(), [], outbox.Result()
        with tempfile.TemporaryDirectory() as d:
            paths = settings.Paths(d)
            settings.save(paths, config(own=True, course_mode=False))
            outbox._send(conn, config(), None, paths, {**ROW, "to_addrs": ["me@example.org"]}, res,
                         lambda *a: sent.append(a))
        self.assertEqual((sent, res.failed), ([], 1))
        self.assertTrue(said(conn, outbox.OWN_NEVER_SENDS), conn.sql)

    def test_no_config_sends_nothing(self):
        conn, sent, res = FakeConn(), [], outbox.Result()
        with tempfile.TemporaryDirectory() as d:
            outbox._send(conn, config(), None, settings.Paths(d), {**ROW, "to_addrs": ["me@example.org"]}, res,
                         lambda *a: sent.append(a))
        self.assertEqual((sent, res.failed), ([], 1))

    def test_drafts_wait_while_off(self):
        conn = FakeConn()
        with self.assertRaises(outbox._Skip):
            outbox._draft(conn, config(own=True, course_mode=False), None, {**ROW, "mode": "draft"}, outbox.Result())
        self.assertTrue(said(conn, outbox.DRAFTS_OFF), conn.sql)
        self.assertFalse(any("status" in q for q, _ in conn.sql), conn.sql)

    def test_changes_wait_while_off(self):
        rows = [{"id": 1, "message_id": "a@x", "action": "star", "label": None, "error": None}]
        conn = FakeConn(rows)
        res = changes.process(conn, config(own=True, course_mode=False), None, None)
        self.assertEqual(res.channels, set())
        self.assertTrue(said(conn, changes.ORGANIZE_OFF), conn.sql)
        self.assertFalse(any("status = 'done'" in q or "status = 'failed'" in q for q, _ in conn.sql), conn.sql)

    def test_no_test_mails(self):
        with self.assertRaisesRegex(RuntimeError, "never go into your own mailbox"):
            case.deliver_test(None, config(own=True, course_mode=False), 1)

    def test_no_course_mode(self):
        self.assertFalse(case.course_mode(config(own=True, course_mode=False)))
        self.assertTrue(case.course_mode(config()))


if __name__ == "__main__":
    unittest.main()
