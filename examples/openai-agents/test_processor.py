import json
import tempfile
import unittest
from importlib.util import find_spec
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from agentview_processor import Snapshot, install

TRACE = "trace_" + "1" * 32
SECRET = "private-canary"


def span(index, kind, parent=None, start=0, end=1):
    return SimpleNamespace(
        trace_id=TRACE, span_id=f"span_{index:024x}",
        parent_id=f"span_{parent:024x}" if parent else None,
        started_at=f"2026-01-01T00:00:0{start}+00:00",
        ended_at=f"2026-01-01T00:00:0{end}+00:00",
        error=None,
        span_data=SimpleNamespace(
            type=kind, name=SECRET, input=SECRET, output=SECRET,
            metadata=SECRET, from_agent=SECRET, to_agent=SECRET,
        ),
    )


def fixture():
    capture = Snapshot()
    tool = span(2, "function", 1, 1, 2)
    tool.error = {"message": SECRET, "data": {"sensitive": SECRET}}
    # Deliberately finish descendants first.
    for item in [tool, span(3, "handoff", 1, 2, 3), span(5, "generation", 4, 4, 5),
                 span(4, "agent", 1, 3, 6), span(1, "agent", None, 0, 7)]:
        capture.on_span_end(item)
    return capture.export()


def spans(snapshot):
    return snapshot["resourceSpans"][0]["scopeSpans"][0]["spans"]


def fields(row):
    return {item["key"]: item["value"]["stringValue"] for item in row["attributes"]}


class ContractTest(unittest.TestCase):
    def test_fixture_and_privacy(self):
        result = fixture()
        self.assertEqual(json.loads(Path(__file__).with_name("fixture.json").read_text()), result)
        self.assertNotIn(SECRET, json.dumps(result))
        _, tool, handoff, nested, response = spans(result)
        self.assertEqual(tool["status"]["code"], 2)
        self.assertEqual(fields(handoff)["agentview.sdk.kind"], "handoff")
        self.assertEqual(nested["parentSpanId"], handoff["parentSpanId"])
        self.assertEqual(response["parentSpanId"], nested["spanId"])
        self.assertEqual(response["status"]["code"], 0)

    def test_late_repeated_incomplete_and_conflicting_callbacks(self):
        processor = Snapshot()
        item = span(1, "function", parent=20)
        processor.on_span_start(item)
        first = spans(processor.export())[0]
        self.assertNotIn("endTimeUnixNano", first)
        self.assertNotEqual(first["spanId"], first["parentSpanId"])
        processor.on_trace_end(None)
        processor.on_span_end(item)
        processor.on_span_end(item)
        processor.on_span_start(item)
        row, = spans(processor.export())
        self.assertEqual(fields(row)["agentview.sdk.state"], "ended")
        processor.on_span_end(span(1, "agent"))
        row, = spans(processor.export())
        self.assertEqual(fields(row)["agentview.sdk.state"], "conflict")
        self.assertNotIn("parentSpanId", row)

    def test_native_identity_and_explicit_public_tool(self):
        processor = Snapshot(public_tools={"read_log"})
        item = span(1, "function")
        item.span_data.name = "read_log"
        processor.on_span_end(item)
        item.trace_id = "trace_" + "2" * 32
        processor.on_span_end(item)
        processor.on_span_end(span(2, SECRET))
        records = spans(processor.export())
        self.assertEqual(len(records), 3)
        self.assertNotEqual(records[0]["traceId"], records[-1]["traceId"])
        self.assertNotEqual(records[0]["spanId"], records[1]["spanId"])
        self.assertEqual(fields(records[0])["gen_ai.tool.name"], "read_log")
        self.assertEqual(fields(records[1])["agentview.sdk.kind"], "unsupported")
        self.assertNotIn(SECRET, json.dumps(records))

    def test_invalid_ids_limits_and_sdk_version(self):
        for key in ("trace_id", "span_id", "parent_id"):
            processor = Snapshot()
            item = span(1, "response")
            setattr(item, key, SECRET)
            processor.on_span_end(item)
            with self.assertRaisesRegex(ValueError, "^Invalid SDK identifier, timestamp or span data$"):
                processor.export()
        processor = Snapshot()
        for n in range(1, 502):
            processor.on_span_end(span(n, "generation"))
        with self.assertRaisesRegex(ValueError, "500"):
            processor.export()
        with patch("agentview_processor.version", return_value="0.0.0"):
            with self.assertRaisesRegex(RuntimeError, "Expected openai-agents"):
                install()

    def test_file_is_private_and_new(self):
        capture = Snapshot()
        capture.on_span_end(span(1, "response"))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "recording.json"
            capture.write(path)
            self.assertEqual(path.stat().st_mode & 0o077, 0)
            self.assertEqual(json.loads(path.read_text()), capture.export())
            with self.assertRaises(FileExistsError):
                capture.write(path)

    @unittest.skipUnless(find_spec("agents"), "install requirements.txt for real SDK callbacks")
    def test_real_sdk_contract_offline(self):
        from demo import demo

        with patch("socket.socket.connect", side_effect=AssertionError("unexpected network")) as connect:
            result = demo().export()
            connect.assert_not_called()
        expected = fixture()
        for data in (expected, result):
            for row in spans(data):
                self.assertGreaterEqual(int(row.pop("endTimeUnixNano")), int(row.pop("startTimeUnixNano")))
        self.assertEqual(result, expected)


if __name__ == "__main__":
    unittest.main()
