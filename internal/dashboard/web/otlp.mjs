import {sdkMapping, applySDKMapping, enforceSDKAliases} from './sdk-evidence.mjs';

// Local OTLP/JSON ExportTraceServiceRequest, mapping v1. Only explicit IDs
// form edges. Neither the resource nor an inferred model identifies a provider.
export const MAX_OTLP_BYTES = 8 * 1024 * 1024;
export const MAX_OTLP_SPANS = 500;
const maxText = 8192;
const providers = new Set([
  'anthropic','aws.bedrock','azure.ai.inference','azure.ai.openai','cohere',
  'deepseek','gcp.gemini','gcp.vertex_ai','google','google_genai','groq',
  'huggingface','ibm.watsonx.ai','mistral_ai','ollama','openai','perplexity','xai',
]);
const modelCalls = new Set(['chat','generate_content','text_completion']);
const operations = new Set([...modelCalls, 'create_agent','embeddings','execute_tool',
  'invoke_agent','invoke_workflow','retrieval']);

function id(value, size) {
  return typeof value === 'string' && value.length === size &&
    /^[0-9a-f]+$/i.test(value) && !/^0+$/.test(value) ? value.toLowerCase() : null;
}

function timestamp(value) {
  if (Number.isSafeInteger(value)) value = String(value);
  return typeof value === 'string' && /^[1-9]\d{0,19}$/.test(value) &&
    BigInt(value) <= 18446744073709551615n ? value : null;
}

function count(value) {
  if (typeof value === 'string' && /^\d{1,16}$/.test(value)) value = Number(value);
  return Number.isSafeInteger(value) && value >= 0 ? value : null;
}

// Compare complete span records before projection, including content that
// won't be retained. Two different answers must not collapse in metadata mode.
function sameRecord(a, b, depth = 0) {
  if (a === b) return true;
  if (depth > 32 || !a || !b || typeof a !== 'object' || typeof b !== 'object' ||
      Array.isArray(a) !== Array.isArray(b)) return false;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length &&
    keys.every(k => Object.hasOwn(b,k) && sameRecord(a[k],b[k],depth+1));
}

// Decode protobuf AnyValue only for the requested GenAI content attributes.
// Reject ambiguous maps, binary parts and excessive nesting as a whole.
function decode(value, depth = 0) {
  if (!value || typeof value !== 'object' || depth > 16 || Object.keys(value).length !== 1) throw Error();
  if (typeof value.stringValue === 'string') return value.stringValue;
  if (typeof value.boolValue === 'boolean') return value.boolValue;
  if (Number.isFinite(value.doubleValue)) return value.doubleValue;
  if (Number.isSafeInteger(value.intValue) || (typeof value.intValue === 'string' && /^-?\d+$/.test(value.intValue))) return value.intValue;
  if (value.arrayValue && Object.keys(value.arrayValue).length === 0) return [];
  if (value.kvlistValue && Object.keys(value.kvlistValue).length === 0) return {};
  if (Array.isArray(value.arrayValue?.values)) return value.arrayValue.values.map(v => decode(v, depth+1));
  if (!Array.isArray(value.kvlistValue?.values)) throw Error();
  const object = Object.create(null);
  for (const part of value.kvlistValue.values) {
    if (typeof part?.key !== 'string' || Object.hasOwn(object, part.key)) throw Error();
    object[part.key] = decode(part.value, depth+1);
  }
  return object;
}

function readContent(value, warn, project) {
  if (value === undefined) return null;
  try {
    const original = decode(value);
    let data = original;
    if (typeof data === 'string' && /^\s*[\[{]/.test(data)) data = JSON.parse(data);
    const text = project(data, original);
    if (text.length <= maxText) return {text, clipped:false};
    warn('Some inputs or outputs were shortened to 8,192 characters.');
    return {text:text.slice(0, maxText), clipped:true};
  } catch {
    warn('Some recorded content could not be interpreted and was omitted.');
    return null;
  }
}

function toolContent(data, original) {
  if (typeof data === 'string') return data;
  // Validate structured content, but never replace a recorded JSON string
  // with a reconstructed value. Numbers, whitespace and repeated keys matter.
  const encoded = JSON.stringify(data, (key, value) => {
    if (/reasoning|thinking|chain.of.thought/i.test(key) ||
        (typeof value?.type === 'string' && /reasoning|thinking/i.test(value.type))) throw Error();
    return value;
  });
  return typeof original === 'string' ? original : encoded;
}

function messageText(messages, warn) {
  if (!Array.isArray(messages)) throw Error();
  const text = [];
  for (const [index, message] of messages.entries()) {
    if (!['user','assistant'].includes(message?.role) || !Array.isArray(message.parts)) {
      warn('Only user and assistant text parts are shown.');
      continue;
    }
    if (messages.length > 1) text.push('[' + (index + 1) + ' · ' + message.role + ']');
    for (const part of message.parts) {
      if (part?.type === 'text' && typeof part.content === 'string') text.push(part.content);
      else warn('Only user and assistant text parts are shown.');
    }
  }
  return text.join('\n');
}

const sessionSources = new Set(['codex', 'claude', 'copilot', 'rovo']);

// Identity must survive exact comparison, never the display label's clipping,
// case folding, whitespace normalization or replacement of invalid characters.
function usableIdentifier(value) {
  return typeof value === 'string' && /^[!-~]{1,256}$/.test(value) &&
    !value.includes('...') && /[A-Za-z0-9]/.test(value) &&
    !/^(?:[<[(]?(?:unknown|none|null|undefined|n\/a|pending|redacted|missing)[>\])]?|[0-]+)$/i.test(value);
}

// These are span-level declarations only. A resource, a provider label or a
// parent span can refer to a different native session. Retain no partial IDs.
function sessionReference(attrs, operation, dropped) {
  const scoped = attrs.has('agentview.source');
  if (!scoped && !attrs.has('gen_ai.conversation.id')) return;
  const sessionID = attrs.get('gen_ai.conversation.id')?.stringValue;
  const source = attrs.get('agentview.source')?.stringValue;
  const tool = attrs.has('gen_ai.tool.call.id');
  const callID = tool ? attrs.get('gen_ai.tool.call.id')?.stringValue : '';
  // A repeated or malformed key is present with an undefined value.
  if (dropped || !usableIdentifier(sessionID) || (scoped && !sessionSources.has(source)) ||
      (tool && (operation !== 'execute_tool' || !usableIdentifier(callID)))) {
    return {status:'invalid'};
  }
  if (!scoped) return {status:'unscoped'};
  return {source, sessionID, callID};
}

// A link points from the dependent span to a required predecessor. Plain
// OTLP links are navigation only. An incomplete declaration cannot be used
// to compute a shorter path by silently dropping a predecessor.
function dependencyKind(link) {
  if (link?.droppedAttributesCount || (link?.attributes !== undefined && !Array.isArray(link.attributes))) return 'invalid';
  const declarations = link?.attributes?.filter(a => a?.key === 'agentview.dependency.kind');
  if (!declarations?.length) return null;
  const value = declarations[0].value;
  return declarations.length === 1 && value?.stringValue === 'finish_to_start' &&
    Object.keys(value).length === 1 ? 'finish_to_start' : 'invalid';
}

function project(raw, source, includeContent, includeSessionRefs, warn, domains) {
  const traceId = raw.traceId.toLowerCase(), spanId = raw.spanId.toLowerCase();
  const parent = id(raw.parentSpanId,16);
  const invalidParent = !parent && raw.parentSpanId !== undefined && raw.parentSpanId !== '';
  if (invalidParent) warn('Some parent IDs were invalid and could not be linked.');
  const links = new Set(), predecessors = [];
  const malformedLinks = raw.links !== undefined && !Array.isArray(raw.links);
  let dependencyGap = malformedLinks || !!raw.droppedLinksCount;
  if (malformedLinks) warn('Malformed span links were omitted.');
  for (const link of Array.isArray(raw.links) ? raw.links : []) {
    const trace = id(link?.traceId,32), span = id(link?.spanId,16);
    const target = trace + '/' + span;
    if (!trace || !span) {
      dependencyGap = true;
      warn('Malformed span links were omitted.');
    } else if (links.size >= 64) {
      dependencyGap = true;
      warn('Only the first 64 distinct links per span are shown.');
    } else {
      const kind = dependencyKind(link);
      if (links.has(target) || kind === 'invalid') dependencyGap = true;
      if (kind === 'finish_to_start' && !links.has(target)) predecessors.push(target);
      links.add(target);
    }
  }
  if (dependencyGap) warn('Incomplete or ambiguous span links prevent dependency measurement.');
  if (raw.droppedLinksCount || raw.droppedAttributesCount || raw.droppedEventsCount)
    warn('The exporter reported dropped attributes, events or links.');
  const start = timestamp(raw.startTimeUnixNano), end = timestamp(raw.endTimeUnixNano);
  if (!start || !end) warn('Some spans have missing or invalid timestamps.');
  const code = raw.status?.code === undefined ? 0 : raw.status.code;
  const status = code === 2 ? 'error' : code === 1 ? 'ok' : 'unset';
  if (![0,1,2].includes(code)) warn('Unrecognized span status codes are shown as unset.');

  const attrs = new Map();
  if (raw.attributes !== undefined && !Array.isArray(raw.attributes)) warn('Malformed span attributes were omitted.');
  for (const a of Array.isArray(raw.attributes) ? raw.attributes : []) {
    if (typeof a?.key !== 'string') continue;
    if (!a.key.startsWith('gen_ai.') && !(includeSessionRefs && a.key === 'agentview.source') &&
        a.key !== 'agentview.usage.basis' && a.key !== 'agentview.work.origin' && a.key !== 'agentview.clock.domain') continue;
    if (attrs.has(a.key)) {
      attrs.set(a.key, undefined);
      warn('Repeated attribute keys were omitted.');
    } else if (a.value && Object.keys(a.value).length === 1) attrs.set(a.key,a.value);
    else {
      attrs.set(a.key,undefined);
      warn('Malformed span attributes were omitted.');
    }
  }
  // Keep only file-local equality, never the exporter’s clock label.
  let clockDomain;
  if (attrs.has('agentview.clock.domain')) {
    const domain = attrs.get('agentview.clock.domain')?.stringValue;
    if (!raw.droppedAttributesCount && usableIdentifier(domain) && /^[A-Za-z0-9_.:-]{1,64}$/.test(domain)) {
      if (!domains.has(domain)) domains.set(domain, domains.size + 1);
      clockDomain = domains.get(domain);
    } else {
      clockDomain = 0;
      warn('Invalid clock declaration. This span has no comparable clock.');
    }
  }
  const attr = name => attrs.get('gen_ai.' + name);
  const label = value => includeContent && typeof value === 'string' ? value.slice(0,128) : '';
  const field = (name, known) => {
    const value = attr(name)?.stringValue;
    return known.has(value) ? value : label(value) || 'unknown';
  };
  const provider = field(attrs.has('gen_ai.provider.name') ? 'provider.name' : 'system', providers);
  const operation = field('operation.name', operations);
  const sessionRef = includeSessionRefs && sessionReference(attrs, operation, raw.droppedAttributesCount);
  const tokens = name => {
    const value = attr('usage.' + name + '_tokens');
    const n = count(value?.intValue);
    if (value && n === null) warn('Invalid token counts were omitted.');
    return n;
  };
  // Keep only known classifications. A damaged declaration cannot safely
  // fall back to per-operation usage or newly performed work.
  const classification = (name, known) => {
    const value = attrs.get(name)?.stringValue;
    if (raw.droppedAttributesCount) return 'unknown';
    if (!attrs.has(name)) return null;
    if (known.includes(value)) return value;
    warn('Invalid work origin or counter basis. Some efficiency measures are unavailable.');
    return 'unknown';
  };
  const workOrigin = classification('agentview.work.origin', ['current','inherited','replayed']);
  const usageBasis = classification('agentview.usage.basis', ['incremental','cumulative']);
  const inputTokens = tokens('input'), cached = tokens('cache_read.input');
  const inconsistentCache = cached !== null && inputTokens !== null && cached > inputTokens;
  if (inconsistentCache) warn('A cache read exceeded reported input tokens. The cached count was omitted.');
  let input, output, prompt, answer = null;
  // The preview may flatten several messages or omit unsupported parts.
  // Only the original unambiguous message can supply assessment evidence.
  function complete(messages, text, role) {
    const only = messages[0];
    return modelCalls.has(operation) && [0,1].includes(code) && !raw.droppedAttributesCount &&
      messages.length === 1 && only?.role === role &&
      (role === 'user' ? Object.keys(only).length === 2 :
        Object.keys(only).length === 3 && ['stop','end_turn'].includes(only.finish_reason)) &&
      Array.isArray(only.parts) && only.parts.length === 1 && only.parts[0]?.type === 'text' &&
      Object.keys(only.parts[0]).length === 2 && text.length <= maxText && text.trim();
  }
  if (includeContent && operation === 'execute_tool') {
    input = readContent(attr('tool.call.arguments'),warn,toolContent);
    output = readContent(attr('tool.call.result'),warn,toolContent);
  } else if (includeContent) {
    input = readContent(attr('input.messages'),warn,messages => {
      const text = messageText(messages,warn);
      if (complete(messages, text, 'user')) prompt = text;
      return text;
    });
    output = readContent(attr('output.messages'),warn,messages => {
      const text = messageText(messages,warn);
      if (complete(messages, text, 'assistant')) answer = text;
      return text;
    });
  }
  return {
    key:traceId + '/' + spanId, traceId, spanId, parentKey:parent ? traceId + '/' + parent : null,
    ...(sessionRef ? {sessionRef} : {}), ...(prompt ? {prompt} : {}),
    ...(invalidParent ? {invalidParent:true} : {}), links:[...links], provider, operation, status,
    start, end, source, name:label(raw.name),
    model:label(attr('response.model')?.stringValue ?? attr('request.model')?.stringValue),
    input:input?.text ?? '', output:output?.text ?? '', answer,
    inputClipped:input?.clipped ?? false, outputClipped:output?.clipped ?? false,
    inputTokens, outputTokens:tokens('output'), tool:label(attr('tool.name')?.stringValue),
    ...(cached !== null && !inconsistentCache ? {cachedInputTokens:cached} : {}),
    ...(clockDomain !== undefined ? {clockDomain} : {}), ...(!dependencyGap && predecessors.length ? {predecessors} : {}),
    ...(dependencyGap ? {dependencyGap} : {}),
    ...(usageBasis ? {usageBasis} : {}), ...(workOrigin ? {workOrigin} : {}),
  };
}

export function parseOTLP(text, {includeContent = false, includeSessionRefs = false} = {}) {
  if (typeof text !== 'string' || text.length > MAX_OTLP_BYTES ||
      new TextEncoder().encode(text).length > MAX_OTLP_BYTES) throw Error('Choose an OTLP JSON file up to 8 MiB.');
  let doc;
  try {
    doc = JSON.parse(text, (key, value, context) => {
      if (['traceId','parentSpanId','spanId'].includes(key) && typeof value === 'string') return value.toLowerCase();
      // Preserve numeric nanoseconds where the browser exposes the original
      // token. Older runtimes leave unsafe numbers unavailable.
      if ((key === 'startTimeUnixNano' || key === 'endTimeUnixNano') &&
          typeof value === 'number' && !Number.isSafeInteger(value)) return context?.source ?? null;
      return value;
    });
  } catch { throw Error('Could not read OTLP JSON. Choose a single complete export.'); }
  if (!Array.isArray(doc?.resourceSpans)) throw Error('Expected an OTLP JSON export with resourceSpans.');

  const records = new Map(), warnings = new Set();
  const warn = text => warnings.add(text);
  let duplicates = 0, omitted = 0;
  const group = values => {
    if (Array.isArray(values)) return values;
    warn('A malformed resource or scope was skipped.');
    return [];
  };
  for (const [i,resource] of doc.resourceSpans.entries()) {
    for (const [j,scope] of group(resource?.scopeSpans).entries()) {
      for (const [k,raw] of group(scope?.spans).entries()) {
        const trace = id(raw?.traceId,32), span = id(raw?.spanId,16);
        if (!trace || !span) {
          omitted++;
          warn('Spans with missing or invalid IDs were omitted.');
          continue;
        }
        const key = trace + '/' + span;
        const previous = records.get(key), mapping = sdkMapping(scope.scope, raw);
        if (previous) {
          if (previous.mapping === mapping && sameRecord(previous.raw,raw)) duplicates++;
          else {
            omitted += previous.raw ? 2 : 1;
            previous.raw = null;
            warn('Conflicting records for the same span ID were excluded.');
          }
        } else if (records.size < MAX_OTLP_SPANS) {
          records.set(key, {raw, mapping, source:`resourceSpans[${i}].scopeSpans[${j}].spans[${k}]`});
        } else {
          omitted++;
          warn('Only the first 500 distinct span IDs were considered.');
        }
      }
    }
  }
  const projected = [], domains = new Map();
  for (const {raw, source, mapping} of records.values()) {
    if (!raw) continue;
    if (!mapping) {
      projected.push(project(raw, source, includeContent === true, includeSessionRefs === true, warn, domains));
      continue;
    }
    const row = project({...raw, attributes:[], links:[]}, source, false, false, warn, domains);
    if (applySDKMapping(row, raw, mapping, includeContent, warn)) projected.push(row);
    else {
      omitted++;
      warn('Invalid OpenAI Agents SDK records were omitted.');
    }
  }
  const spans = enforceSDKAliases(projected, warn);
  // SDK aliases can remove ordinary OTLP links after projection.
  for (const span of spans) {
    if (span.predecessors?.some(key => !span.links.includes(key))) {
      delete span.predecessors;
      span.dependencyGap = true;
    }
  }
  omitted += projected.length - spans.length;
  if (!spans.length) warn('No usable spans in this export.');
  return {spans, warnings:[...warnings], duplicates, omitted};
}
