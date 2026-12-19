// A synthetic OTLP export. The built-in investigation uses the same import
// path as a local file, including the explicit cross-attempt span link.
const traceId = 'e7c189347af54b719a11d434636cd017';
const id = n => n.toString(16).padStart(16, '0');
const nanos = ms => String(1794700800000000000n + BigInt(ms) * 1000000n);
const message = (role, content) => JSON.stringify([{
  role, parts: [{type: 'text', content}],
  ...(role === 'assistant' ? {finish_reason: 'stop'} : {})
}]);

function span(index, parent, name, provider, operation, start, end, fields = {}) {
  const {error, link, tool, args, result, input, output, usage} = fields;
  const attributes = {
    'provider.name': provider, 'operation.name': operation, 'tool.name': tool,
    'tool.call.arguments': JSON.stringify(args, null, 2), 'tool.call.result': JSON.stringify(result, null, 2),
    'input.messages': input && message('user', input),
    'output.messages': output && message('assistant', output),
    'usage.input_tokens': usage?.[0], 'usage.output_tokens': usage?.[1]
  };
  return {
    traceId, spanId: id(index), name,
    ...(parent ? {parentSpanId: id(parent)} : {}),
    ...(link ? {links: [{traceId, spanId: id(link)}]} : {}),
    startTimeUnixNano: nanos(start), endTimeUnixNano: nanos(end),
    status: {code: error ? 2 : 1},
    attributes: Object.entries(attributes).filter(([,v]) => v !== undefined).map(([key, v]) => ({
      key: 'gen_ai.' + key, value: typeof v === 'number' ? {intValue: String(v)} : {stringValue: v}
    }))
  };
}

const question = 'Why did the discount test fail? Check the build log before recommending a change.';
const evidence = 'The fixture passes 10% but the assertion expects 20%.';
const answer = evidence + ' Confirm the intended discount before editing the test. No rerun is recorded.';
const spans = [
  span(1, 0, 'Build investigator', 'openai', 'invoke_agent', 0, 4800, {input:question}),
  span(2, 1, 'Plan investigation', 'openai', 'chat', 120, 780, {
    input: question, output: 'Ask the reviewer to inspect the build artifacts and compare the input with the assertion.',
    usage: [162, 24]
  }),
  span(3, 1, 'Review test failure', 'anthropic', 'invoke_agent', 860, 3730, {
    input: 'Read build 41 and explain the discrepancy.', output: evidence
  }),
  span(4, 3, 'Read build log', 'anthropic', 'execute_tool', 1050, 1880, {
    tool: 'read_artifact', args: {build: 41, path: 'test.log'},
    result: {status: 404, error: 'Artifact missing. Check the build manifest.'}, error: true
  }),
  span(5, 3, 'List artifacts', 'anthropic', 'execute_tool', 1210, 2060, {
    tool: 'list_artifacts', args: {build: 41}, result: {files: ['unit/test.log', 'coverage.out']}
  }),
  span(6, 3, 'Retry with correct path', 'anthropic', 'execute_tool', 2210, 2740, {
    tool: 'read_artifact', args: {build: 41, path: 'unit/test.log'}, link: 4,
    result: {test: 'TestTotalWithDiscount', input: '1000 cents, 10% discount', got: 900, want: 800}
  }),
  span(7, 3, 'Compare expectation', 'anthropic', 'chat', 2870, 3650, {
    input: 'The test applies 10% to 1000 cents. It reports 900 and expects 800. Explain.',
    output: evidence, usage: [255, 19]
  }),
  span(8, 1, 'Answer the developer', 'openai', 'chat', 3850, 4740, {
    input: evidence + ' Summarize the finding and next step.', output: answer, usage: [321, 38]
  })
];

export const demoTrace = JSON.stringify({resourceSpans: [{scopeSpans: [{
  scope: {name: 'agentview.synthetic'}, spans
}]}]});
