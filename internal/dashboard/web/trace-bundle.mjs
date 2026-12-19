import {analyzeTrace} from './trace-analysis.mjs';

// The versioned branch format has a fixed vocabulary. In particular, an
// opt-in OTLP import may contain arbitrary provider and operation names.
export const MAX_BUNDLE_BYTES = 256 * 1024;
const maxSpans = 500, maxLinks = 64, maxMs = 30 * 24 * 60 * 60 * 1000;
const format = 'agentview.trace-branch';
const providers = new Set([
  'unknown','anthropic','aws.bedrock','azure.ai.inference','azure.ai.openai','cohere',
  'deepseek','gcp.gemini','gcp.vertex_ai','google','google_genai','groq',
  'huggingface','ibm.watsonx.ai','mistral_ai','ollama','openai','perplexity','xai',
]);
const operations = new Set([
  'unknown','chat','generate_content','text_completion','create_agent','embeddings',
  'execute_tool','invoke_agent','invoke_workflow','retrieval','handoff','unsupported',
]);
const statuses = new Set(['ok','error','unset']);
const integer = (value, max) => Number.isSafeInteger(value) && value >= 0 && value <= max;
const exact = (item, fields) => item && typeof item === 'object' && !Array.isArray(item) &&
  Object.keys(item).length === fields.length && fields.every(field => Object.hasOwn(item, field));

function check(ok) {
  if (!ok) throw Error('Invalid AgentView trace branch. Expected a complete version 1 bundle.');
}

function branchRows(spans, rootKey) {
  check(Array.isArray(spans) && spans.length > 0 && spans.length <= maxSpans);
  const keys = new Set();
  for (const s of spans) {
    check(typeof s?.traceId === 'string' && s.traceId && typeof s.spanId === 'string' && s.spanId &&
      s.key === s.traceId + '/' + s.spanId && !keys.has(s.key));
    check(s.parentKey === null || (typeof s.parentKey === 'string' && s.parentKey));
    keys.add(s.key);
    check(Array.isArray(s.links) && s.links.length <= maxLinks &&
      s.links.every(key => typeof key === 'string' && key) &&
      new Set(s.links).size === s.links.length);
    for (const value of [s.start, s.end]) {
      check(value === null || (typeof value === 'string' && /^\d{1,20}$/.test(value)));
    }
  }
  const root = spans.find(s => s.key === rootKey);
  check(root);
  // A replay contains no raw boundary evidence. Exporting it afresh would
  // silently clear the original parent's omission and missing link counts.
  if (root.traceId === 'bundle') throw Error('Export a branch from the original trace.');
  // Preorder keeps the whole descendant subtree contiguous. Only recorded
  // parentage expands the branch. A link never pulls in a sibling or trace.
  const {rows} = analyzeTrace(spans.filter(s => s.traceId === root.traceId));
  const first = rows.findIndex(row => row.key === rootKey);
  if (rows[first].relation === 'cycle') throw Error('Cannot export a branch rooted in a parent cycle.');
  let end = first + 1;
  while (end < rows.length && rows[end].depth > rows[first].depth) end++;
  const branch = rows.slice(first, end);
  if (branch.some(row => row.links.includes(row.key))) throw Error('Cannot save a branch containing a self link.');
  return branch;
}

// Import counts concern raw records. They are distinct from the loaded spans
// excluded by the selected branch. Never copy the exporter's diagnostic text.
function checkImport(info) {
  const limit = 8 * 1024 * 1024; // At most one record per byte in an OTLP file.
  check(exact(info,['omitted','duplicates','hasWarnings']) &&
    integer(info.omitted,limit) && integer(info.duplicates,limit - info.omitted) &&
    typeof info.hasWarnings === 'boolean');
}

export function serializeBranch(spans, rootKey, imported = null) {
  const rows = branchRows(spans, rootKey);
  const index = new Map(rows.map((s, i) => [s.key, i]));
  let omittedLinks = 0, origin = null;
  for (const span of spans) {
    const inside = index.has(span.key);
    for (const link of span.links) if (inside !== index.has(link)) omittedLinks++;
    // v1 has no work-origin field. Withhold both offsets so replay
    // cannot silently turn inherited or uncertain time into current work.
    if (inside && rows[index.get(span.key)].startMs !== null) {
      const t = BigInt(span.start);
      if (origin === null || t < origin) origin = t;
    }
  }
  // Subtract the branch's own epoch before rounding. Neither absolute times
  // nor relative positions of omitted work are part of this projection.
  const offset = value => {
    if (value === null) return null;
    const ms = Number((BigInt(value) - origin) / 1000000n);
    return integer(ms, maxMs) ? ms : null;
  };
  const items = rows.map((row, i) => {
    const startMs = row.startMs === null ? null : offset(row.start);
    return {
      parent: i === 0 ? null : index.get(row.parentKey),
      links: row.links.filter(key => index.has(key)).map(key => index.get(key)),
      provider: providers.has(row.provider) ? row.provider : 'unknown',
      operation: operations.has(row.operation) ? row.operation : 'unknown',
      status: statuses.has(row.status) ? row.status : 'unset',
      startMs,
      endMs: startMs !== null && row.durationMs !== null ? offset(row.end) : null,
    };
  });
  let originalImport = null;
  if (imported !== null) {
    check(Array.isArray(imported.warnings));
    originalImport = {
      omitted:imported.omitted, duplicates:imported.duplicates, hasWarnings:imported.warnings.length > 0,
    };
    checkImport(originalImport);
  }
  return JSON.stringify({
    format, version:1, originalImport, omitted:spans.length - rows.length,
    omittedParent:!!(rows[0].parentKey || rows[0].invalidParent),
    omittedLinks, spans:items,
  });
}

function validate(doc) {
  check(exact(doc,['format','version','originalImport','omitted','omittedParent','omittedLinks','spans']));
  if (doc.originalImport !== null) checkImport(doc.originalImport);
  check(doc.format === format && doc.version === 1 && typeof doc.omittedParent === 'boolean');
  const rows = doc.spans;
  check(Array.isArray(rows) && rows.length > 0 && rows.length <= maxSpans);
  check(integer(doc.omitted, maxSpans - rows.length));
  let remaining = (rows.length + doc.omitted) * maxLinks;
  let timed = false, zero = false;
  for (const [i,row] of rows.entries()) {
    check(exact(row,['parent','links','provider','operation','status','startMs','endMs']));
    // Each item after the root points strictly backward, so every item is
    // reachable from one root and a cyclic parent chain cannot be imported.
    check(i === 0 ? row.parent === null : integer(row.parent, i - 1));
    check(Array.isArray(row.links) && row.links.length <= maxLinks &&
      row.links.every(link => integer(link,rows.length - 1) && link !== i) &&
      new Set(row.links).size === row.links.length);
    remaining -= row.links.length;
    check(providers.has(row.provider) && operations.has(row.operation) && statuses.has(row.status));
    if (row.startMs === null) check(row.endMs === null);
    else {
      check(integer(row.startMs,maxMs) && (row.endMs === null ||
        (integer(row.endMs,maxMs) && row.endMs >= row.startMs)));
      timed = true;
      if (row.startMs === 0) zero = true;
    }
  }
  check((!timed || zero) && integer(doc.omittedLinks,remaining));
}

export function parseBundle(text) {
  if (typeof text !== 'string' || text.length > MAX_BUNDLE_BYTES ||
      new TextEncoder().encode(text).length > MAX_BUNDLE_BYTES) {
    throw Error('Choose a branch file up to 256 KiB.');
  }
  let doc;
  try { doc = JSON.parse(text); } catch { throw Error('Could not read the branch JSON.'); }
  validate(doc);
  const warnings = ['Redacted branch. IDs are local aliases. Times are relative to this branch in whole milliseconds.'];
  const info = doc.originalImport;
  warnings.push(info ? 'Original import · ' + info.omitted + (info.omitted === 1 ? ' record omitted · ' : ' records omitted · ') +
    info.duplicates + (info.duplicates === 1 ? ' duplicate collapsed · ' : ' duplicates collapsed · ') + (info.hasWarnings ? 'warnings present' : 'no warnings reported') :
    'Original import counts unavailable.');
  warnings.push('Clock and dependency declarations are unavailable. Missing offsets can include excluded or incompatible intervals.');
  warnings.push('The original source may contain additional gaps. The replay cannot verify completeness.');
  if (doc.omittedParent) warnings.push('The selected span’s parent is outside this branch or missing.');
  if (doc.omittedLinks) warnings.push(doc.omittedLinks + (doc.omittedLinks === 1 ? ' link' : ' links') + ' omitted at the branch boundary.');
  // Non-OTLP aliases cannot be mistaken for recorded trace or session IDs.
  const alias = i => 'span-' + String(i + 1).padStart(3,'0');
  const key = i => 'bundle/' + alias(i);
  const nanos = ms => ms === null ? null : String(BigInt(ms) * 1000000n);
  const spans = doc.spans.map((row,i) => ({
    key:key(i), traceId:'bundle', spanId:alias(i), source:'Branch item ' + (i + 1),
    parentKey:row.parent === null ? null : key(row.parent), links:row.links.map(key),
    provider:row.provider, operation:row.operation, status:row.status,
    start:nanos(row.startMs), end:nanos(row.endMs),
    input:'', output:'', answer:null, inputClipped:false, outputClipped:false,
    tool:'', name:'', model:'', inputTokens:null, outputTokens:null,
  }));
  return {spans, warnings, duplicates:0, omitted:doc.omitted};
}
