// Analyze one complete analyzeTrace result. Only an explicit declaration
// gives an OTLP link a finish-to-start meaning.
const models = new Set(['chat','text_completion','generate_content','embeddings']);
const namedWaits = new Set(['wait_agent','collaboration.wait_agent']);
const groups = ['tool','model','wait'];
const ms = ns => Number(ns) / 1e6;
const interval = row => row.start !== null && row.end !== null && BigInt(row.end) >= BigInt(row.start);

function category(row) {
  if (row.operation === 'execute_tool') return namedWaits.has(row.tool) ? 'wait' : 'tool';
  return models.has(row.operation) ? 'model' : null;
}

// Longest source-to-sink sum in the declared subgraph only. Parentage,
// ordinary links and timestamp order never create edges. One predecessor
// pointer per vertex keeps joins and ties bounded without enumerating paths.
function dependencyPath(rows, clockMismatch, omitted) {
  const gap = reason => ({reason});
  if (rows[0]?.traceId === 'bundle') return gap('Redaction removes dependency and clock declarations.');
  if (rows.some(row => row.dependencyGap)) return gap('Links were incomplete, repeated or malformed.');
  if (!rows.some(row => row.predecessors?.length)) return gap('No explicit finish-to-start links.');
  if (omitted) return gap('The import omitted records. Dependencies may be incomplete.');
  if (clockMismatch) return gap('Clock domains differ or are invalid.');
  const all = new Map(rows.map((row,i) => [row.key, {row, ordinal:i+1, next:[], pending:0}]));
  for (const node of all.values()) {
    const {predecessors = [], links} = node.row;
    if (predecessors.length > 64 || new Set(predecessors).size !== predecessors.length) {
      return gap('Repeated or excessive dependencies.');
    }
    for (const key of predecessors) {
      const before = all.get(key);
      if (!before || !links.includes(key)) return gap('A dependency is missing or outside this trace.');
      before.next.push(node);
      node.pending++;
    }
  }
  const vertices = [...all.values()].filter(node => node.pending || node.next.length);
  for (const {row} of vertices) {
    if (row.excluded) return gap('A dependency touches excluded work.');
    if (!row.clockDomain || row.clockDomain !== vertices[0].row.clockDomain) return gap('A shared clock is not declared.');
    if (!interval(row)) return gap('A dependency has missing or reversed timestamps.');
    const parent = all.get(row.parentKey)?.row;
    if (parent && interval(parent) &&
        (BigInt(row.start) < BigInt(parent.start) || BigInt(row.end) > BigInt(parent.end))) {
      return gap('A dependency extends outside its parent. Check recorded clocks.');
    }
  }
  const queue = vertices.filter(node => !node.pending);
  let best = null, reversed = false;
  // Rows already have a stable, source-independent display order. For tied
  // paths retain the first example and propagate the fact of the tie.
  function consider(current, candidate) {
    if (!current || candidate.sum > current.sum) return {...candidate};
    if (candidate.sum === current.sum) current.tied = true;
    return current;
  }
  for (let i = 0; i < queue.length; i++) {
    const node = queue[i];
    const start = BigInt(node.row.start), end = BigInt(node.row.end);
    const path = {sum:(node.prefix?.sum ?? 0n) + end - start, tied:node.prefix?.tied ?? false, node};
    if (!node.next.length) best = consider(best, path);
    for (const next of node.next) {
      if (end > BigInt(next.row.start)) reversed = true;
      next.prefix = consider(next.prefix, path);
      if (!--next.pending) queue.push(next);
    }
  }
  if (queue.length !== vertices.length) return gap('A cycle prevents dependency ordering.');
  if (reversed) return gap('A predecessor finishes after its dependent starts. Check recorded clocks.');
  const steps = [];
  for (let node = best.node; node; node = node.prefix?.node) {
    steps.push({key:node.row.key, ordinal:node.ordinal, durationMs:node.row.durationMs});
  }
  return {durationMs:ms(best.sum), tied:best.tied, connected:vertices.length, steps:steps.reverse()};
}

// Sweep half-open intervals [start, end). Use the original decimal timestamps,
// never the chart's floating point offsets. Every slice belongs to one bucket.
export function analyzeWaits({rows, clockMismatch}, {omitted = 0} = {}) {
  if (rows.length > 500) throw Error('Select a trace with at most 500 loaded spans.');
  const byKey = new Map(rows.map(row => [row.key,row]));
  if (byKey.size !== rows.length || rows.some(row => row.traceId !== rows[0].traceId)) {
    throw Error('Expected one trace with unique span identities.');
  }
  const calls = Object.fromEntries(groups.map(kind => [kind,{total:0,timed:0,longest:null}]));
  const edges = [];
  let first = null, last = null, timed = 0, outsideParent = 0, unnamedTools = 0, excluded = 0;
  for (const [index,row] of rows.entries()) {
    if (row.excluded) { excluded++; continue; }
    const start = row.start === null ? null : BigInt(row.start);
    const complete = interval(row);
    const end = complete ? BigInt(row.end) : start;
    if (start !== null && (first === null || start < first)) first = start;
    if (end !== null && (last === null || end > last)) last = end;
    if (complete) timed++;
    const parent = byKey.get(row.parentKey);
    if (!clockMismatch && parent && complete && interval(parent) &&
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
    elapsedMs:null, calls, timed, total:rows.length-excluded, excluded, outsideParent, unnamedTools,
    dependency:dependencyPath(rows, clockMismatch, omitted),
    exclusiveMs:{tool:null,model:null,wait:null,overlap:null,uncovered:null},
    waitUnionMs:null, longestGap:null, peak:null, criticalPathMs:null,
    cycle:rows.some(row => row.relation === 'cycle'),
    branch:rows[0]?.traceId === 'bundle',
  };
  if (!timed || clockMismatch) return result;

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
  const timing = analyzeWaits(graph, records);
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
  if (timing.excluded) note('Excluded spans · ' + timing.excluded +
    '. Inherited, replayed or uncertain work stays visible outside timing and tool counts.');
  if (graph.clockMismatch) note('Clock declarations conflict or are invalid. No combined timeline is available.');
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
  const path = timing.dependency;
  if (path.reason) {
    note('Critical path unavailable. ' + (timing.cycle ? 'Parent cycle detected. ' : '') + path.reason);
  } else {
    panel.append(make('h4','Longest measured dependency path · ' + duration(path.durationMs)));
    note('Explicit finish-to-start links connect ' + path.connected + ' of ' + graph.rows.length +
      ' spans on one declared clock. Sum of durations along one path. Gaps are excluded.' +
      (path.tied ? ' Multiple paths tie. One is shown.' : ''));
    const steps = make('div');
    steps.className = 'refs';
    for (const [i,step] of path.steps.entries()) {
      if (i === 4 && path.steps.length > 8) steps.append(make('span',(path.steps.length-8) + ' steps hidden'));
      if (i >= 4 && i < path.steps.length-4) continue;
      const button = make('button','Step ' + (i+1) + ' · Span ' + step.ordinal + ' · ' + duration(step.durationMs));
      button.className = 'link';
      button.onclick = () => jump(step.key);
      steps.append(button);
    }
    panel.append(steps);
    note('The exporter declares ordering. This cannot establish a complete critical path or actual blocking time.');
  }
  note('Parentage and ordinary span links do not prove blocking dependencies. Call intervals include overhead and cannot isolate runtime or inference latency.');
  container.replaceChildren(panel);
}
