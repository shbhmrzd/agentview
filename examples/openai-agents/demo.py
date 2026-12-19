"""Emit synthetic spans via the real SDK. No agent, tool or model is invoked."""

import argparse

from agentview_processor import install


def demo():
    processor = install()
    from agents.tracing import agent_span, function_span, generation_span, handoff_span, trace

    def sid(index):
        return f"span_{index:024x}"

    with trace("Synthetic investigation", trace_id="trace_" + "1" * 32):
        with agent_span("Investigator", span_id=sid(1)):
            with function_span("read_log", input="sample arguments", span_id=sid(2)) as tool:
                tool.set_error({"message": "sample failure", "data": None})
            with handoff_span("Investigator", "Reviewer", span_id=sid(3)):
                pass
            with agent_span("Reviewer", span_id=sid(4)):
                with generation_span(input=[{"role": "user", "content": "sample input"}], span_id=sid(5)):
                    pass
    return processor


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", help="New JSON file in a private directory")
    args = parser.parse_args()
    demo().write(args.path)
