// Parentage uses full trace/span keys. A span link is separate evidence and
// never makes its target a parent, even when the original parent is missing.
function cycleMembers(byKey) {
  const seen = new Set(), cycles = new Set();
  for (const start of byKey.keys()) {
    if (seen.has(start)) continue;
    const path = new Set();
    let key = start;
    while (byKey.has(key) && !seen.has(key)) {
      seen.add(key);
      path.add(key);
      key = byKey.get(key).span.parentKey;
    }
    // Only the repeated part of this walk is cyclic. Descendants still
    // belong to their recorded parents.
    while (path.delete(key)) {
      cycles.add(key);
      key = byKey.get(key).span.parentKey;
    }
  }
  return cycles;
}

function compare(a, b) {
  if (a === b) return 0;
  return a < b ? -1 : 1;
}

function displayOrder(a, b) {
  if (a.start === null && b.start !== null) return 1;
  if (b.start === null && a.start !== null) return -1;
  return compare(a.start, b.start) || compare(a.span.key, b.span.key);
}

// Subtract epoch nanoseconds as integers before converting to display units.
function milliseconds(ns) {
  return Number(ns) / 1e6;
}

function toolOverlap(edges) {
  if (!edges.length) return null;
  edges.sort((a, b) => compare(a.time, b.time));
  let previous = edges[0].time, active = 0, overlap = 0n;
  for (const {time, delta} of edges) {
    // Charge each interval once, even when three or more tool spans overlap.
    if (active >= 2) overlap += time - previous;
    active += delta;
    previous = time;
  }
  return milliseconds(overlap);
}

// Accept normalized, unique spans from parseOTLP. Times describe the selected
// spans on their recorded clocks, with no inference of waits or causality.
export function analyzeTrace(spans, loadedSpans) {
  const warnings = new Set();
  const nodes = spans.map(span => ({
    span,
    start: span.start === null ? null : BigInt(span.start),
    end: span.end === null ? null : BigInt(span.end),
    children: [],
  })).sort(displayOrder);
  const byKey = new Map(nodes.map(node => [node.span.key, node]));
  const cycles = cycleMembers(byKey);
  const roots = [], edges = [];
  const first = nodes[0]?.start;
  let last = first, timed = 0, toolTotal = 0;

  for (const node of nodes) {
    const {span, start, end} = node;
    const parent = byKey.get(span.parentKey);
    if (cycles.has(span.key)) {
      node.relation = 'cycle';
      warnings.add('Parent cycle detected. Its members are displayed separately.');
    } else if (parent) {
      node.relation = 'child';
      parent.children.push(node);
      if (start !== null && parent.start !== null && start < parent.start) {
        warnings.add('A child starts before its parent. Recorded clocks may differ.');
      }
    } else if (span.parentKey || span.invalidParent) {
      node.relation = 'missing';
      warnings.add('A parent is missing or invalid. Its children appear at the top level.');
    } else {
      node.relation = 'root';
    }
    if (node.relation !== 'child') roots.push(node);
    if (span.links.some(key => !byKey.has(key) && !loadedSpans?.has(key))) {
      warnings.add('A linked span is missing from the loaded data.');
    }

    const tool = span.operation === 'execute_tool';
    if (tool) toolTotal++;
    if (start !== null && start > last) last = start;
    node.durationMs = null;
    if (start === null || end === null) {
      warnings.add('Some timestamps are missing. Only complete intervals contribute to overlap.');
    } else if (end < start) {
      warnings.add('A span ends before it starts. Its duration is unavailable.');
    } else {
      timed++;
      node.durationMs = milliseconds(end - start);
      if (end > last) last = end;
      if (tool) edges.push({time: start, delta: 1}, {time: end, delta: -1});
    }
  }

  // Iterative pre-order traversal also works for deeply nested exports.
  const rows = [], stack = roots.reverse();
  while (stack.length) {
    const {span, relation, start, durationMs, children, depth = 0} = stack.pop();
    const startMs = start === null ? null : milliseconds(start - first);
    rows.push({...span, depth, relation, startMs, durationMs});
    for (let i = children.length - 1; i >= 0; i--) {
      children[i].depth = depth + 1;
      stack.push(children[i]);
    }
  }
  const timing = {
    elapsedMs: timed ? milliseconds(last - first) : null,
    overlapMs: toolOverlap(edges),
    timed, total: nodes.length, toolTimed: edges.length / 2, toolTotal,
  };
  return {rows, timing, warnings: [...warnings]};
}
