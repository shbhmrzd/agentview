const reader = s => JSON.stringify([s.path, s.kind, s.reader_id, s.generation, s.revision]);

export class HistoryOwnerError extends Error {
  constructor() { super('History has missing or conflicting session or agent identities. Inspect individual records in History.'); }
}

// Use a fresh unfiltered cursor. Its JSONL generation is local to this read,
// independent of the live observer. Saved snapshots have revision-scoped
// pairing within a single window, so never join adjacent snapshot pages.
export async function loadWorkHistory(api, session, signal, onProgress = () => {}, {consequences = false} = {}) {
  const snapshot = session.capture_mode === 'snapshot_observation';
  const events = [];
  let cursor, readAt, scope, diagnostics = 0, remaining = 16 * 1024 * 1024;
  let limited = false, omitted = 0;
  for (let count = 1; count <= 25; count++) {
    signal.throwIfAborted();
    const params = new URLSearchParams({id:session.id});
    if (cursor) params.set('cursor', cursor);
    else if (consequences) params.set('consequences', '1');
    const page = await api('/api/history?' + params, signal);
    signal.throwIfAborted();
    if (page.owner_conflict) throw new HistoryOwnerError();
    const {source, snapshot_coverage:coverage} = page;
    if (!source?.path || source.path !== session.path || !page.read_at ||
        page.searching || Object.keys(page.query || {}).length ||
        (snapshot ? !coverage || source.kind !== 'snapshot' || !source.revision || source.revision !== session.snapshot_revision :
          coverage || source.kind !== 'jsonl' || !source.reader_id || page.page !== count)) throw Error();
    scope ??= reader(source);
    readAt ??= page.read_at;
    if (scope !== reader(source) || readAt !== page.read_at || !Array.isArray(page.events) ||
        page.events.length > 254 || page.events.some(e => reader(e.source) !== scope)) throw Error();
    // Bound retained metadata too, including repeated excerpts and source IDs.
    remaining -= JSON.stringify(page.events).length;
    if (remaining < 0) { limited = true; break; }
    events.push(...page.events);
    diagnostics += Object.values(page.diagnostic_counts || {}).reduce((sum,n) => sum + n, 0);
    onProgress(events.length);
    if (snapshot) {
      omitted = coverage.omitted_before + coverage.omitted_after;
      break;
    }
    cursor = page.next_cursor;
    if (!cursor) break;
    if (count === 25) limited = true;
  }
  return {events, readAt, diagnostics, limited, omitted, partial:limited || diagnostics > 0 || omitted > 0};
}
