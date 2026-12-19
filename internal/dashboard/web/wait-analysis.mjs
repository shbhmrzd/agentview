// Analyze one complete analyzeTrace result. Tree order and span links are
// navigation evidence. Neither is a finish-to-start dependency.
const models = new Set(['chat','text_completion','generate_content','embeddings']);
const namedWaits = new Set(['wait_agent','collaboration.wait_agent']);
const groups = ['tool','model','wait'];
const ms = ns => Number(ns) / 1e6;
const interval = row => row.start !== null && row.end !== null && BigInt(row.end) >= BigInt(row.start);

function category(row) {
  if (row.operation === 'execute_tool') return namedWaits.has(row.tool) ? 'wait' : 'tool';
  return models.has(row.operation) ? 'model' : null;
}

// Sweep half-open intervals [start, end). Use the original decimal timestamps,
// never the chart's floating point offsets. Every slice belongs to one bucket.
export function analyzeWaits({rows}) {
  if (rows.length > 500) throw Error('Select a trace with at most 500 loaded spans.');
  const byKey = new Map(rows.map(row => [row.key,row]));
  if (byKey.size !== rows.length || rows.some(row => row.traceId !== rows[0].traceId)) {
    throw Error('Expected one trace with unique span identities.');
  }
  const calls = Object.fromEntries(groups.map(kind => [kind,{total:0,timed:0,longest:null}]));
  const edges = [];
  let first = null, last = null, timed = 0, outsideParent = 0, unnamedTools = 0;
  for (const [index,row] of rows.entries()) {
    const start = row.start === null ? null : BigInt(row.start);
    const complete = interval(row);
    const end = complete ? BigInt(row.end) : start;
    if (start !== null && (first === null || start < first)) first = start;
    if (end !== null && (last === null || end > last)) last = end;
    if (complete) timed++;
    const parent = byKey.get(row.parentKey);
    if (parent && complete && interval(parent) &&
        (start < BigInt(parent.start) || end > BigInt(parent.end))) outsideParent++;

    const kind = category(row);
    if (!kind) continue;
    if (kind === 'tool' && !row.tool) unnamedTools++;
    const stats = calls[kind];
    stats.total++;
    if (!complete) continue;
    stats.timed++;
    const witness = {key:row.key,ordinal:index + 1,kind};
    const elapsed = end - start;
    if (!stats.longest || stats.longest.ns < elapsed) stats.longest = {...witness,ns:elapsed};
    if (elapsed > 0n) edges.push({at:start,add:true,witness}, {at:end,add:false,witness});
  }
  for (const {longest} of Object.values(calls)) {
    if (!longest) continue;
    longest.durationMs = ms(longest.ns);
    delete longest.ns;
  }
  const result = {
    elapsedMs:null, calls, timed, total:rows.length, outsideParent, unnamedTools,
    exclusiveMs:{tool:null,model:null,wait:null,overlap:null,uncovered:null},
    waitUnionMs:null, longestGap:null, peak:null, criticalPathMs:null,
    cycle:rows.some(row => row.relation === 'cycle'),
    branch:rows[0]?.traceId === 'bundle',
  };
  if (!timed) return result;

  const totals = {tool:0n,model:0n,wait:0n,overlap:0n,uncovered:0n};
  const active = new Set();
  let previous = first, waits = 0, waitUnion = 0n, gap = null;
  const advance = at => {
    if (previous === at) return;
    const delta = at - previous;
    if (!active.size) {
      totals.uncovered += delta;
      if (!gap || delta > gap.delta) gap = {start:previous,end:at,delta};
    } else if (active.size === 1) {
      totals[active.values().next().value.kind] += delta;
    } else {
      totals.overlap += delta;
      if (!result.peak || result.peak.count < active.size) {
        const [a,b] = active;
        result.peak = {count:active.size,offsetMs:ms(previous-first),examples:[a,b]};
      }
    }
    if (waits) waitUnion += delta;
    previous = at;
  };
  edges.sort((a,b) => a.at === b.at ? 0 : a.at < b.at ? -1 : 1);
  for (const {at,add,witness} of edges) {
    advance(at);
    if (add) active.add(witness);
    else active.delete(witness);
    if (witness.kind === 'wait') waits += add ? 1 : -1;
  }
  advance(last);
  result.elapsedMs = ms(last-first);
  for (const kind of groups) {
    if (calls[kind].timed) result.exclusiveMs[kind] = ms(totals[kind]);
  }
  if (groups.some(kind => calls[kind].timed)) result.exclusiveMs.overlap = ms(totals.overlap);
  result.exclusiveMs.uncovered = ms(totals.uncovered);
  if (calls.wait.timed) result.waitUnionMs = ms(waitUnion);
  if (gap) result.longestGap = {startMs:ms(gap.start-first),endMs:ms(gap.end-first),durationMs:ms(gap.delta)};
  return result;
}

// Called once per trace, independent of how much the replay slider reveals.
export function mountWaitAnalysis(container, graph, {duration, jump, records}) {
  const timing = analyzeWaits(graph);
  const make = (tag,text) => {
    const element = container.ownerDocument.createElement(tag);
    if (text != null) element.textContent = text;
    return element;
  };
  const panel = make('details');
  panel.className = 'note';
  panel.append(make('summary','Where did the time go? · ' + duration(timing.elapsedMs) + ' recorded window'));
  const note = text => panel.append(make('p',text));
  note((timing.branch ? 'Whole redacted branch · relative milliseconds. ' :
    'Whole selected trace · recorded Unix timestamps. ') +
    'Includes spans hidden by replay. Comparisons assume aligned clocks.');
  if (timing.outsideParent) note('Some spans extend outside their parent interval. Clocks may differ or work may be asynchronous.');
  if (timing.timed < timing.total) note('Complete intervals: ' + timing.timed + ' of ' + timing.total +
    '. Missing or reversed times leave coverage uncertain.');
  if (records.omitted || records.warnings.length || graph.warnings.length) {
    note('See coverage notes for limitations. Missing calls may change this breakdown.');
  }

  if (timing.elapsedMs !== null) {
    const list = make('dl');
    const pair = (label,value) => list.append(make('dt',label),make('dd',duration(value)));
    const slices = timing.exclusiveMs;
    pair('One tool call',slices.tool);
    pair('One model call',slices.model);
    pair('One named wait call',slices.wait);
    pair('Two or more calls',slices.overlap);
    pair('No measured call',slices.uncovered);
    panel.append(list);
    note('Each instant counts once. Overlap includes nested calls. Uncovered time can include scheduling, logging or unrecorded work.');
    const gap = timing.longestGap;
    if (gap) note('Longest uncovered interval · ' + duration(gap.durationMs) + ' from ' +
      duration(gap.startMs) + ' to ' + duration(gap.endMs) + ' after the window starts.');
    if (timing.waitUnionMs !== null) note('Named waits including overlap · ' + duration(timing.waitUnionMs) +
      '. This time is already included above.');
    const examples = make('div');
    examples.className = 'refs';
    const example = (label,span) => {
      const button = make('button',label + ' · Span ' + span.ordinal);
      button.className = 'link';
      button.onclick = () => jump(span.key);
      examples.append(button);
    };
    const labels = {tool:'tool call',model:'model call',wait:'named wait'};
    for (const kind of groups) {
      const {longest} = timing.calls[kind];
      if (longest) example('Longest ' + labels[kind] + ' · ' + duration(longest.durationMs),longest);
    }
    if (examples.childElementCount) {
      panel.append(make('h4','Inspect recorded intervals'),examples);
      if (timing.peak) {
        const {count,offsetMs,examples:pair} = timing.peak;
        examples.append(make('p','Peak · ' + count + ' calls at +' + duration(offsetMs) + '. Two examples'));
        for (const item of pair) example('Overlapping ' + labels[item.kind],item);
      }
    }
  }
  if (!timing.calls.wait.timed) note('No complete named wait call is available. Wait time is unknown.');
  note('Only tools named wait_agent or collaboration.wait_agent count as named waits. A name cannot establish blocking time or a successful join.');
  if (timing.unnamedTools) note('Some tool names are unavailable. Their spans remain in the tool category.');
  note('Critical path unavailable. ' + (timing.cycle ? 'Parent cycle detected. ' : '') +
    'Parentage and span links do not prove blocking dependencies. Call intervals include overhead and cannot isolate runtime or inference latency.');
  container.replaceChildren(panel);
}
