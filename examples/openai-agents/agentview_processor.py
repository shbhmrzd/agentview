"""An opt-in, in-memory snapshot of the public OpenAI Agents SDK span callbacks."""

import json
import os
import re
from dataclasses import dataclass
from datetime import datetime, timezone
from importlib.metadata import version
from threading import Lock

SDK_VERSION = "0.13.4"
SCOPE = {"name": "agentview.openai-agents", "version": "1"}
MAX_SPANS = 500
OPERATIONS = {
    "agent": "invoke_agent",
    "function": "execute_tool",
    "handoff": "handoff",
    "generation": "generate_content",
    "response": "generate_content",
}


def _id(value, prefix, length):
    if not isinstance(value, str) or not re.fullmatch(prefix + "[0-9a-f]{%d}" % length, value):
        raise ValueError("Invalid SDK identifier")
    if not value[len(prefix):].strip("0"):
        raise ValueError("Zero SDK identifier")
    return value


def _nanos(timestamp):
    if not timestamp:
        return None
    dt = datetime.fromisoformat(timestamp.replace("Z", "+00:00"))
    if dt.tzinfo is None:
        raise ValueError("SDK timestamp lacks an offset")
    delta = dt - datetime(1970, 1, 1, tzinfo=timezone.utc)
    return str(((delta.days * 86400 + delta.seconds) * 1000000 + delta.microseconds) * 1000)


@dataclass(frozen=True)
class _Span:
    parent: str | None
    kind: str
    start: str | None
    end: str | None
    state: str
    tool: str | None


def _combine(old, new):
    if old is None or old == new:
        return new
    # An end may arrive before a repeated start. Only combine compatible records.
    if (old.parent, old.kind, old.start, old.tool) == (new.parent, new.kind, new.start, new.tool):
        if old.state == "incomplete":
            return new
        if new.state == "incomplete":
            return old
    return _Span(None, "unsupported", None, None, "conflict", None)


class Snapshot:
    """One bounded capture. Call write explicitly outside the SDK callbacks."""

    def __init__(self, public_tools=()):
        self._public_tools = frozenset(public_tools)
        if not all(isinstance(n, str) and re.fullmatch(r"[A-Za-z0-9_.-]{1,128}", n) for n in self._public_tools):
            raise ValueError("Expected short public tool names")
        self._records = {}
        self._problem = None
        self._lock = Lock()

    def on_trace_start(self, trace):
        pass  # Do not retain trace objects, names, group IDs or metadata.

    def on_trace_end(self, trace):
        pass  # Late span callbacks still belong to their own trace ID.

    def on_span_start(self, span):
        self._record(span, False)

    def on_span_end(self, span):
        self._record(span, True)

    def _record(self, span, finished):
        with self._lock:
            if self._problem:
                return
            try:
                key = (_id(span.trace_id, "trace_", 32), _id(span.span_id, "span_", 24))
                if key not in self._records and len(self._records) >= MAX_SPANS:
                    self._problem = "Capture exceeds 500 distinct spans"
                    return
                parent = span.parent_id
                if parent is not None:
                    _id(parent, "span_", 24)
                data = span.span_data
                kind = data.type if data.type in OPERATIONS else "unsupported"
                tool = data.name if kind == "function" and data.name in self._public_tools else None
                start = _nanos(span.started_at)
                end = _nanos(span.ended_at) if finished else None
                state = "ended" if start and end else "incomplete"
                if finished and span.error is not None:
                    state = "error"
                item = _Span(parent, kind, start, end, state, tool)
                self._records[key] = _combine(self._records.get(key), item)
            except Exception:
                # Never propagate a callback failure or disclose raw SDK values.
                self._problem = "Invalid SDK identifier, timestamp or span data"

    def force_flush(self):
        pass  # Synchronous projection has no queue.

    def shutdown(self):
        pass  # No worker, open files or SDK objects to release.

    def export(self):
        with self._lock:
            if self._problem:
                raise ValueError(self._problem)
            records = self._records.copy()
        if not records:
            raise ValueError("No spans captured. Check that SDK tracing is enabled.")

        # SDK IDs are 96 bits. Assign export-local OTLP IDs without truncation.
        # Include missing parents so these edges never point at unrelated spans.
        identities = set(records)
        for (trace, _), item in records.items():
            if item.parent:
                identities.add((trace, item.parent))
        ids = {}
        for trace, native in sorted(identities):
            namespace = ids.setdefault(trace, {})
            namespace[native] = f"{len(namespace) + 1:016x}"
        spans = []
        for (trace, native), item in sorted(records.items()):
            fields = {
                "agentview.sdk.version": SDK_VERSION,
                "agentview.sdk.trace_id": trace,
                "agentview.sdk.span_id": native,
                "agentview.sdk.kind": item.kind,
                "agentview.sdk.state": item.state,
                "gen_ai.operation.name": OPERATIONS.get(item.kind, "unsupported"),
            }
            row = {
                "traceId": trace.removeprefix("trace_"),
                "spanId": ids[trace][native],
                "name": "SDK " + item.kind,
                "status": {"code": 2 if item.state == "error" else 0},
            }
            if item.parent:
                fields["agentview.sdk.parent_id"] = item.parent
                row["parentSpanId"] = ids[trace][item.parent]
            if item.tool:
                fields["gen_ai.tool.name"] = item.tool
            if item.start:
                row["startTimeUnixNano"] = item.start
            if item.end:
                row["endTimeUnixNano"] = item.end
            row["attributes"] = [
                {"key": name, "value": {"stringValue": value}}
                for name, value in fields.items()
            ]
            spans.append(row)
        return {"resourceSpans": [{"scopeSpans": [{"scope": SCOPE.copy(), "spans": spans}]}]}

    def write(self, path):
        snapshot = self.export()
        with open(path, "x", encoding="utf-8", opener=lambda p, flags: os.open(p, flags, 0o600)) as f:
            json.dump(snapshot, f, separators=(",", ":"))
            f.write("\n")


def install(public_tools=()):
    """Replace all SDK processors in this process before starting any traces."""
    if version("openai-agents") != SDK_VERSION:
        raise RuntimeError(f"Expected openai-agents=={SDK_VERSION}")
    from agents.tracing import TracingProcessor, set_trace_processors

    class LocalProcessor(Snapshot, TracingProcessor):
        pass

    processor = LocalProcessor(public_tools)
    set_trace_processors([processor])
    return processor
