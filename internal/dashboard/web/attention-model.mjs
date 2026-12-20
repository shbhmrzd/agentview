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
  const times = new Map();
  function include(conversation, source) {
    if (!conversation || !(source.metrics?.failure_evidence > 0)) return;
    if (!families.has(conversation)) families.set(conversation, {conversation, sources: []});
    families.get(conversation).sources.push(source);
    times.set(source, recordedTime(source.metrics.last_failure_at));
  }
  for (const row of visibleRows) {
    if (grouped) {
      for (const member of row.members) include(row, member);
    } else {
      include(inventory.bySource.get(row.id), row);
    }
  }

  // Stable identifiers break ties so unrelated file updates do not reshuffle
  // equal or undated failures. Never substitute file activity for failure time.
  function newest(a, b) {
    const left = times.get(a), right = times.get(b);
    return right.ms - left.ms || right.remainder - left.remainder;
  }
  const rows = [...families.values()];
  for (const row of rows) row.sources.sort((a, b) => newest(a, b) || a.id.localeCompare(b.id));
  return rows.sort((a, b) => newest(a.sources[0], b.sources[0]) ||
    a.conversation.id.localeCompare(b.conversation.id) || a.sources[0].id.localeCompare(b.sources[0].id));
}
