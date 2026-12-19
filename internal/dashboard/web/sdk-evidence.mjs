// The optional example in examples/openai-agents defines a closed mapping.
// An SDK describes the instrumentation, never the provider of a model call.
const scopeName = 'agentview.openai-agents', sdkVersion = '0.13.4';
const operations = new Map([
  ['agent','invoke_agent'], ['function','execute_tool'], ['handoff','handoff'],
  ['generation','generate_content'], ['response','generate_content'], ['unsupported','unsupported'],
]);
const fields = new Set(['agentview.sdk.version', 'agentview.sdk.trace_id', 'agentview.sdk.span_id',
  'agentview.sdk.parent_id', 'agentview.sdk.kind', 'agentview.sdk.state', 'gen_ai.operation.name', 'gen_ai.tool.name']);

// Distinguish absent and unsupported versions before duplicate detection.
// An SDK record with a damaged scope must never fall through to raw OTLP.
export function sdkMapping(scope, raw) {
  if (scope?.name === scopeName) return scope.version === '1' ? 'v1' : 'invalid';
  if (Array.isArray(raw.attributes) &&
      raw.attributes.some(a => typeof a?.key === 'string' && a.key.startsWith('agentview.sdk.'))) return 'invalid';
  return null;
}

const nativeSpan = id => typeof id === 'string' && /^span_(?!0{24}$)[0-9a-f]{24}$/.test(id);

// The caller supplies an OTLP projection with content, attributes and links
// removed. Restore only fields described by v1, even on a content opt-in.
export function applySDKMapping(row, raw, mapping, includeContent, warn) {
  const fieldsByName = new Map();
  if (mapping !== 'v1') {
    warn('Unsupported or missing OpenAI Agents SDK mapping version. Affected spans were omitted.');
    return false;
  }
  if (!Array.isArray(raw.attributes) || raw.droppedAttributesCount ||
      (raw.links !== undefined && (!Array.isArray(raw.links) || raw.links.length))) return false;
  for (const attr of raw.attributes) {
    if (!fields.has(attr?.key)) {
      warn('Attributes outside the OpenAI Agents SDK mapping were ignored.');
      continue;
    }
    if (fieldsByName.has(attr.key) || typeof attr.value?.stringValue !== 'string' ||
        Object.keys(attr.value).length !== 1) return false;
    fieldsByName.set(attr.key, attr.value.stringValue);
  }
  const field = key => fieldsByName.get('agentview.sdk.' + key);
  const version = field('version'), traceId = field('trace_id'), spanId = field('span_id');
  const kind = field('kind'), state = field('state'), parentId = field('parent_id') ?? null;
  const operation = operations.get(kind), tool = fieldsByName.get('gen_ai.tool.name');
  if (version !== sdkVersion) {
    warn('Unsupported or missing OpenAI Agents SDK version. Expected 0.13.4.');
    return false;
  }
  if (traceId !== 'trace_' + row.traceId || !nativeSpan(spanId) || row.invalidParent ||
      (row.parentKey ? !nativeSpan(parentId) : parentId !== null) ||
      !operation || operation !== fieldsByName.get('gen_ai.operation.name') ||
      (tool !== undefined && (kind !== 'function' || !/^[A-Za-z0-9_.-]{1,128}$/.test(tool)))) return false;
  if (!['ended','error','conflict','incomplete'].includes(state) ||
      raw.status?.code !== (state === 'error' ? 2 : 0) ||
      (state === 'ended' && (!row.start || !row.end)) ||
      (state === 'incomplete' && row.start && row.end) ||
      (state === 'conflict' && (kind !== 'unsupported' || row.start || row.end || parentId))) return false;
  if (state === 'conflict') warn('Conflicting SDK callbacks left a marker without a reliable parent or timing.');
  else if (kind === 'unsupported') warn('Unsupported SDK span types appear without their names or payloads.');
  if (state === 'incomplete') warn('Incomplete SDK spans have no confirmed end-to-end timing.');
  row.sdk = {version, kind, state, traceId, spanId, parentId};
  row.operation = operation;
  if (includeContent === true && tool) row.tool = tool;
  return true;
}

// OTLP span IDs here are export-local aliases of 96-bit SDK IDs. Validate
// both directions, including parent claims, before exposing any edges. Two
// exports can assign the same ordinal to unrelated spans.
export function enforceSDKAliases(spans, warn) {
  const sdkTraces = new Set(spans.filter(row => row.sdk).map(row => row.traceId));
  if (!sdkTraces.size) return spans;
  const byAlias = new Map(), byNative = new Map(), invalid = new Set();
  function register(row, alias, nativeId) {
    const native = row.sdk.traceId + '/' + nativeId;
    if ((byAlias.has(alias) && byAlias.get(alias) !== native) ||
        (byNative.has(native) && byNative.get(native) !== alias)) invalid.add(row.traceId);
    byAlias.set(alias, native);
    byNative.set(native, alias);
  }
  for (const row of spans) {
    if (row.sdk) {
      register(row, row.key, row.sdk.spanId);
      if (row.parentKey) register(row, row.parentKey, row.sdk.parentId);
    } else {
      if (sdkTraces.has(row.traceId)) invalid.add(row.traceId);
      row.links = row.links.filter(key => {
        if (!sdkTraces.has(key.split('/')[0])) return true;
        warn('External links to export-local SDK aliases were omitted.');
        return false;
      });
    }
  }
  if (invalid.size) warn('Traces with conflicting SDK aliases or mixed identity scopes were omitted.');
  return spans.filter(row => !invalid.has(row.traceId));
}

export function appendSDKEvidence(panel, {sdk}) {
  if (!sdk) return;
  const box = document.createElement('div');
  box.className = 'sdk-evidence';
  const add = (parent, tag, text) => {
    const el = document.createElement(tag);
    el.textContent = text;
    parent.append(el);
    return el;
  };
  add(box, 'h4', 'OpenAI Agents SDK · ' + sdk.version);
  add(box, 'p', 'Mapping v1 · ' + sdk.kind + ' · ' + sdk.state);
  const note = {
    agent:'Parent IDs record nesting. They cannot establish delegation.',
    function:'The function span identifies this occurrence. A separate tool call ID is unavailable.',
    handoff:'Handoff recorded. Recipient and delivery are unverified.',
    unsupported:'This SDK span type has no supported payload mapping.',
  }[sdk.kind] ?? 'The SDK does not identify the model provider.';
  add(box, 'p', sdk.state === 'conflict' ? 'Conflicting callbacks. Parent and timing are unavailable.' : note);
  const ids = add(box, 'details', '');
  ids.className = 'source';
  add(ids, 'summary', 'Original SDK identifiers');
  for (const [label, value] of [['Trace',sdk.traceId],['Span',sdk.spanId],['Parent',sdk.parentId]]) {
    if (!value) continue;
    add(ids, 'small', label);
    add(ids, 'code', value);
  }
  panel.append(box);
}
