# OpenAI Agents SDK local trace example

Open [fixture.json](fixture.json) in **Trace explorer → Open OTLP file**. This synthetic example shows a failed function, a handoff and a nested agent. The handoff and nested agent are siblings in the SDK trace. That relationship alone cannot prove that a handoff reached its target.

The browser and normal AgentView installation need no Python dependencies. To generate your own example use Python 3.12 and [openai-agents 0.13.4](https://github.com/openai/openai-agents-python/tree/v0.13.4). From the repository root, run

```sh
cd examples/openai-agents
work="$(mktemp -d)"
python3.12 -m venv "$work/venv"
"$work/venv/bin/python" -m pip install -r requirements.txt
"$work/venv/bin/python" -B -m unittest -v test_processor
"$work/venv/bin/python" -B demo.py "$work/workflow.json"
echo "$work/workflow.json"
```

Dependency installation requires a package source. The demo and tests run offline after setup. They create tracing spans directly without running an agent, calling a model, executing a tool or using API credentials. The contract fixture uses fixed timestamps. The demo records the local clock. With Python 3.12 alone the same test command runs the projection tests and skips the real SDK case.

## Opt in from an application

Copy [agentview_processor.py](agentview_processor.py) into an application using the pinned SDK. In a dedicated process, install the processor once before starting any traces. Keep SDK tracing enabled.

```python
from agentview_processor import install

capture = install()
# Run your existing instrumented application and await all work.
capture.write("workflow.json")  # choose a new path in a private directory
```

The SDK normally sends traces to its backend. The example uses [set_trace_processors](https://github.com/openai/openai-agents-python/blob/v0.13.4/src/agents/tracing/__init__.py) to **replace all processors for this process**, including the default exporter. Adding a processor with `add_trace_processor` leaves the original exporters active. This setting cannot undo earlier exports or control other processes, separate application logging or the application's own model requests. See [SDK tracing](https://openai.github.io/openai-agents-python/tracing/) and the [public processor contract](https://github.com/openai/openai-agents-python/blob/v0.13.4/src/agents/tracing/processor_interface.py).

Each callback copies a small set of structural fields into memory. Only `write` creates a file, with owner-only permissions on macOS and Linux. It refuses to overwrite an existing file. Processor shutdown and flush callbacks do not save anything. Late events can be included by writing a fresh snapshot to a different path. A crash before writing loses the in-memory snapshot.

## Mapping v1

The OTLP JSON scope is `agentview.openai-agents` version `1`. Each projected span records the SDK version, original IDs, span type, timing and observed state. Other SDK versions are rejected at installation.

| SDK span type | Operation | Evidence |
| --- | --- | --- |
| `agent` | `invoke_agent` | Parent ID records structural nesting. Nesting alone cannot establish delegation or delivery. |
| `function` | `execute_tool` | The function span ID identifies this occurrence. The pinned SDK exposes no independent tool call ID on this span. |
| `handoff` | `handoff` | The SDK emitted a handoff span. No target link is inferred from a name or timestamp. |
| `generation`, `response` | `generate_content` | Model operation only. The SDK does not establish the model provider. |
| Other types | `unsupported` | Keep the position in the hierarchy. Omit the custom name and data. |

- An explicit SDK error produces OTLP error status. Otherwise status stays unset. A completed span alone cannot verify an outcome. Missing ends stay incomplete. Repeated matching observations collapse. Conflicts in the retained fields produce an unsupported marker. Excluded fields never take part in comparison.
- The [SDK generates](https://github.com/openai/openai-agents-python/blob/v0.13.4/src/agents/tracing/provider.py) `trace_` followed by 32 lowercase hex digits and `span_` followed by 24. The example accepts only these nonzero ID shapes. OTLP trace IDs omit the prefix. Its shorter span IDs use distinct, sorted ordinals within each trace, including references to missing parents. Ordinals can change between snapshots. Use the original trace/span pair for comparisons. No session identity or cross-provider link is invented.
- The processor rejects malformed IDs and captures over 500 distinct spans at export. A new capture is required after a rejected record. Exported metadata can still reveal activity and identifiers. Keep the file local.
- Prompts, arguments, results, error text, raw attributes, workflow names and agent names are excluded. Tool names are hidden unless explicitly permitted, for example `install(public_tools={"read_log"})`. The viewer also requires content opt-in to show those names. The [SDK span definitions](https://github.com/openai/openai-agents-python/blob/v0.13.4/src/agents/tracing/span_data.py) describe which fields exist.
