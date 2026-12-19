// Resolve normalized OTLP spans against the complete dashboard snapshot, not
// the filtered inventory. A dashboard id identifies a file, and a group_id
// can identify a parent. Neither substitutes for an adapter's session_id.
export function resolveSessionLinks(spans, sessions) {
  const owners = new Map();
  for (const session of sessions) {
    if (typeof session?.agent !== 'string' || typeof session.session_id !== 'string' || !session.session_id) continue;
    const key = session.agent + '\0' + session.session_id;
    // Count all copies, including unavailable sources and Claude subagents
    // sharing the same session ID. Discovery order cannot decide ownership.
    owners.set(key, owners.has(key) ? null : session);
  }

  return spans.map(span => {
    const link = {span, status:'unlinked', session:null, callID:''};
    const ref = span.sessionRef;
    if (!ref) return link;
    if (ref.status) return {...link, status:ref.status};
    const session = owners.get(ref.source + '\0' + ref.sessionID);
    if (session === null) return {...link, status:'ambiguous'};
    if (typeof session?.id !== 'string' || !session.id ||
        session.status !== 'watching') {
      return {...link, status:'missing'};
    }
    // A call ID scopes a history search. It does not assert that a request
    // or result exists, is unique or was created by this span.
    return {span, status:'linked', session, callID:ref.callID};
  });
}
