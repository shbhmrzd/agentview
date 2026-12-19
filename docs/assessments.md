# Assess recorded prompt outcomes

Use the **Assessment notebook** in [Trace explorer](trace-explorer.md) to check a specific answer against an expectation. The notebook uses one open file and can compare calls from different traces in it. The labels and judgments stay in this tab. AgentView never sends a prompt, executes a transcript or calls a model to grade an answer.

## Try the discount investigation

1. In the bundled demo choose **Answer the developer** and expand **Assessment notebook**. Inspect the input and answer above it.
2. Enter `discount` for **Task ID**, choose **A · Baseline** for **Prompt version**, and enter `v1` for **Rubric version**.
3. Set **Criterion** to `Names both discount rates`. Choose **Literal contains** as the judge and enter `The fixture passes 10% but the assertion expects 20%.` as the expected answer.
4. Choose **Save assessment**. The answer includes the sentence, so the criterion is **Supported**. One of the three model calls is graded. The pass rate is 1/1 even though the first attempt to read the log failed.
5. Change the judge to **Exact match** and save again. The result becomes **Contradicted** because the answer also recommends a next step. Saving replaces the previous criterion on this call. **Remove assessment** returns it to unreviewed.

The same tools could accompany an incorrect answer. The notebook grades the recorded prompt and answer on the selected model call. If its inbound user message is absent, the assessment stays **Insufficient evidence**. Even agreement with the reviewer's conclusion cannot verify delivery of a message from that reviewer.

## Compare two prompt versions

Open an OTLP file with **Include content on next import** enabled. Choose two model calls that address the same task. They can belong to different traces. Grade the first as **A · Baseline**. Follow a link under **Open prompt and answer evidence** to the second call, use **Reuse criterion** to copy the first call's settings, then save it as **B · Candidate**. Reuse leaves a human verdict ungraded until you choose one.

A and B are your labels for this file. The viewer does not infer prompt versions from their order or wording. It requires exactly one of each per task ID. Criterion, rubric version, judge and expected answer must match. With two graded versions, a change from supported to contradicted is a **Regression**. The reverse is an **Improvement**. The other comparisons show an unchanged verdict, an ungraded pair, a missing side, repeated assignments or mismatched settings. Check the source links for other differences such as the model or the tools available. A pair alone cannot establish why the result changed.

## Read the counts

- **Eligible** includes every loaded `chat`, `generate_content` or `text_completion` span across the file unless you choose **Exclude this case** and save a reason. This includes calls outside the current trace or replay step. Exclusions remain visible with their reasons. Omitted import records are reported separately.
- **Graded** counts supported plus contradicted cases. Unreviewed calls and insufficient evidence stay in the denominator for coverage. Each model call contributes at most one saved assessment. The pass rate divides supported by graded and is unavailable at zero graded cases.
- **Text checks** use case-sensitive exact equality or literal substring matching. Line endings are normalized and spaces count. A match cannot establish factual accuracy. **Human review** records your explicit judgment against the versioned criterion and permits an optional expected answer. The breakdown reports each kind of judge separately.
- Both judges need one user text message and one complete assistant text response on the same model span. A recognized stop reason and an unset or OK status are required. Multiple messages, filtered parts, clipped previews, dropped attributes or missing content leave the case ungraded. A tool result cannot supply the answer.

## Privacy and reset

The notebook is available in the demo and for content-enabled OTLP imports with recognized model calls. Metadata-only imports and redacted branch replays hide it. Unsaved edits clear on another selection. Saved assessments survive selection changes within this file, including jumps between traces. A successful new import, demo reset or reload discards them. A failed import leaves the previous view in place. AgentView writes no assessments to browser storage and includes none in [branch exports](trace-bundles.md). Treat task labels, expectations and human judgments as sensitive when sharing your screen.
