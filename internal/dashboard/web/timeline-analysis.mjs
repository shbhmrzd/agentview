import {requestEvidence} from './repeated-work.mjs';

// The adapter admits a plain wait only for the native agent-ID form.
// functions.wait refers to an execution cell and has no agent semantics.
const waitsForAgent = new Set(['wait_agent','functions.wait_agent','collaboration.wait_agent']);
const same = (a,b) => a.lane === b.lane && a.index === b.index;

// Compute again on the revealed graph. A launch can already precede the
// first child record in the layout while its receipt is still hidden.
function longestChain(frame, selected) {
  const chains = frame.lengths.map(() => []);
  for (const step of frame.shown) {
    let previous;
    for (const point of step.predecessors) {
      const candidate = chains[point.lane]?.[point.index];
      if (!candidate) continue;
      const cross = point.lane !== step.lane;
      if (cross && !frame.links(step).some(link => same(point,link))) continue;
      if (!previous || candidate.length > previous.length ||
          (cross && candidate.length === previous.length)) previous = candidate;
    }
    const chain = {step,previous,length:(previous?.length || 0)+1};
    chains[step.lane][step.index] = chain;
    if (same(step,selected)) {
      const path = [];
      for (let node = chain; node; node = node.previous) {
        path.push({lane:node.step.lane,index:node.step.index});
      }
      return path.reverse();
    }
  }
  return [];
}

// The native adapters normalize source times to UTC RFC3339Nano. Keeping
// all digits catches backward steps hidden by millisecond rounding.
function sourceTime(event) {
  if (event.time_status !== 'source' || typeof event.time !== 'string') return null;
  const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z$/.exec(event.time);
  if (!match) return null;
  const stamp = match[1] + '.000Z';
  const ms = Date.parse(stamp);
  if (!Number.isFinite(ms) || new Date(ms).toISOString() !== stamp) return null;
  return BigInt(ms)*1000000n + BigInt((match[2] || '').padEnd(9,'0'));
}

// Index the uninterrupted runs of source timestamps once per revealed
// lane so overlapping wait requests never need repeated interval scans.
function waitReader(events) {
  const evidence = requestEvidence(events);
  const times = events.map(sourceTime);
  let start = 0;
  const runs = times.map((time,i) => {
    if (time == null || times[i-1] == null || time < times[i-1]) start = i;
    return start;
  });
  return index => {
    const request = events[index];
    const {result} = evidence(index);
    const response = events[result];
    const a = request.source, b = response?.source;
    const expected = request.native_type === 'assistant' ? 'user' : 'response_item:function_call_output';
    if (request.correlation_status !== 'pending' || !request.id || request.partial_record ||
        request.inherited || request.checkpoint_replay || !response || response.tool !== request.tool ||
        response.inherited || response.checkpoint_replay ||
        !['assistant','response_item:function_call'].includes(request.native_type) || response.native_type !== expected ||
        !a?.reader_id || !a.path || !(a.generation > 0) || a.kind !== 'jsonl' ||
        b?.kind !== a.kind || b.reader_id !== a.reader_id ||
        b.path !== a.path || b.generation !== a.generation || !(b.offset > a.offset)) return {result:null,ms:null};
    if (runs[result] !== runs[index]) return {result,ms:null};
    const ms = Number((times[result]-times[index])/1000000n);
    if (response.duration_ms != null && response.duration_ms !== ms) return {result,ms:null};
    return {result,ms};
  };
}

// The caller supplies an opted-in frame from timelineOrder. Each interval
// describes one recorded request and response. Keep waits separate even
// when their time ranges overlap or an agent's clock differs from another.
export function timelineAnalysis(frame, lanes, step) {
  if (!frame.visible(step)) return {path:[],waits:[],gaps:[]};
  const path = longestChain(frame,step), readers = [], waits = [], gaps = new Set();
  for (const {lane,index} of frame.shown) {
    const {events} = lanes[lane].history;
    const event = events[index], op = event.coordination?.operation;
    if (event.kind !== 'tool.requested') continue;
    const known = op === 'wait_agent' ? waitsForAgent.has(event.tool) :
      op === 'wait' && (event.tool === 'wait' || event.tool === 'collaboration.wait');
    if (!known) continue;
    readers[lane] ??= waitReader(events.slice(0,frame.lengths[lane]));
    const {result,ms} = readers[lane](index);
    if (result == null) gaps.add('Some waits have no unique response in the revealed records.');
    else if (ms == null) gaps.add('Some wait intervals have missing, inconsistent or decreasing source times.');
    waits.push({lane,index,result,ms});
  }
  return {path,waits,gaps:[...gaps]};
}
