// Source timestamps are RFC3339Nano. Date.parse handles offsets but loses
// fractional digits beyond milliseconds, so retain those for close events.
function recordedTime(value) {
  const ms = Date.parse(value);
  if (!Number.isFinite(ms)) return {ms: Number.MIN_SAFE_INTEGER, remainder: 0};
  const digits = value.match(/\.\d{3}(\d{1,6})/)?.[1] ?? '';
  return {ms, remainder: Number(digits.padEnd(6, '0'))};
}

// Grouped filters admit whole families. In All sources, a visible source
// must never pull in hidden siblings. Use the inventory's own family objects
// as keys so a provisional ID cannot collide with a recorded session ID.
export function attentionRows(inventory, visibleRows, grouped) {
  const families = new Map();
  function include(conversation, source) {
    if (!conversation || !(source.metrics?.failure_evidence > 0)) return;
    if (!families.has(conversation)) families.set(conversation, {conversation, sources: []});
    families.get(conversation).sources.push(source);
  }
  for (const row of visibleRows) {
    if (grouped) {
      for (const member of row.members) include(row, member);
    } else {
      include(inventory.bySource.get(row.id), row);
    }
  }

  return sortGroups([...families.values()]);
}

function sortGroups(rows) {
  const times = new Map();
  for (const {sources} of rows) {
    for (const s of sources) times.set(s, recordedTime(s.metrics.last_failure_at));
  }
  // Stable identifiers break ties so unrelated file updates do not reshuffle
  // equal or undated failures. Never substitute file activity for failure time.
  function newest(a, b) {
    const left = times.get(a), right = times.get(b);
    return right.ms - left.ms || right.remainder - left.remainder;
  }
  for (const row of rows) row.sources.sort((a, b) => newest(a, b) || a.id.localeCompare(b.id));
  return rows.sort((a, b) => newest(a.sources[0], b.sources[0]) ||
    a.conversation.id.localeCompare(b.conversation.id) || a.sources[0].id.localeCompare(b.sources[0].id));
}

// Summaries expose only the last failure kind. These filters deliberately do
// not imply that earlier records had the same kind or belong to one retry.
export function triageRows(rows, {kind = 'all', repeated = false, order = 'recent'} = {}) {
  const filtered = rows.map(({conversation, sources}) => ({conversation, sources: sources.filter(source =>
    (kind === 'all' || (kind === 'other' ? !['tool.result', 'hook.summary', 'api.error'].includes(source.metrics.last_failure_kind) :
      source.metrics.last_failure_kind === kind)) && (!repeated || source.metrics.failure_evidence > 1))
  })).filter(row => row.sources.length);
  const sorted = sortGroups(filtered);
  if (order === 'records') {
    // Recent evidence breaks equal-count ties, including within families.
    for (const row of sorted) row.sources.sort((a, b) => b.metrics.failure_evidence - a.metrics.failure_evidence);
    sorted.sort((a, b) => b.sources[0].metrics.failure_evidence - a.sources[0].metrics.failure_evidence);
  }
  return sorted;
}

export function attentionReason(source) {
  const count = source.metrics.failure_evidence;
  return count > 1 ? `${count} recorded failures in this source. They may be unrelated. A later attempt may have succeeded.` :
    'One recorded failure in this source. A later attempt may have succeeded.';
}

// False means the Mac inbox has a pending finding. A missing target has
// no shared finding and keeps the dashboard's page-local review semantics.
export function inboxReview(desktop, target) {
  if (target && typeof desktop?.[target] === 'boolean') return desktop[target];
}

// Match local marks to the source version as well as the count so a
// replacement with the same number of failures reopens it.
export function createReviews() {
  const seen = new Map();
  function version(source) {
    const m = source.metrics;
    return JSON.stringify([source.agent, source.session_id, source.reader_id,
      source.generation, source.snapshot_revision, m.failure_evidence, m.last_failure_kind, m.last_failure_at]);
  }
  return {
    pendingCount(sessions, desktop) {
      let count = 0;
      for (const source of sessions) {
        if (!(source.metrics?.failure_evidence > 0)) continue;
        const reviewed = inboxReview(desktop, source.menu_target) ??
          (seen.has(source.id) && seen.get(source.id) === version(source));
        if (!reviewed) count++;
      }
      return count;
    },
    mark(source) { seen.set(source.id, version(source)); },
    undo(source) { seen.delete(source.id); },
    refresh(sessions, desktop) {
      if (!seen.size) return;
      const stale = new Set(seen.keys());
      for (const s of sessions) {
        if (seen.has(s.id) && inboxReview(desktop, s.menu_target) === undefined &&
            s.metrics?.failure_evidence > 0 && seen.get(s.id) === version(s)) stale.delete(s.id);
      }
      for (const id of stale) seen.delete(id);
    },
    split(rows, desktop) {
      if (!seen.size && !desktop) return {pending:rows, reviewed:[]};
      const pending = [], reviewed = [];
      for (const {conversation, sources} of rows) {
        const todo = [], done = [];
        for (const source of sources) {
          const reviewed = inboxReview(desktop, source.menu_target) ??
            (seen.has(source.id) && seen.get(source.id) === version(source));
          (reviewed ? done : todo).push(source);
        }
        if (todo.length) pending.push({conversation, sources:todo});
        if (done.length) reviewed.push({conversation, sources:done});
      }
      // A reviewed child must no longer determine the position of its
      // remaining siblings. Each queue orders just its own evidence.
      return {pending:sortGroups(pending), reviewed:sortGroups(reviewed)};
    }
  };
}
