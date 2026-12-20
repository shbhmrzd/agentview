import {recordedChecks} from './check-evidence.mjs';
import {sameDelegationRead} from './delegated-verification.mjs';
import {requestEvidence} from './repeated-work.mjs';

// Only the literal endpoints of a unique, paired launch can link a return.
// A task path needs its own receipt. A nickname or the last segment won't do.
function endpoints(link, {author, recipient} = {}) {
  if (author === link.child.session_id && recipient === link.parent.session_id)
    return /^[\w.-]+$/.test(author) && /^[\w.-]+$/.test(recipient);
  const path = link.refs.related_agent_paths[0];
  if (!path || path !== author || !/^\/[\w-]+(?:\/[\w-]+)+$/.test(path)) return false;
  const owner = path.slice(0,path.lastIndexOf('/'));
  return recipient === owner && (!link.parent.context?.agent_path || link.parent.context.agent_path === owner);
}

// A Codex spawn receipt can precede work. Instead, require the last child
// answer to appear exactly once in a structured final return in the parent.
// Compare the two records verbatim, including trailing whitespace.
function codexReturn(link, parent, child) {
  const index = child.length - (child.at(-1).kind === 'turn.ended' ? 2 : 1);
  const answer = child[index];
  if (answer?.kind !== 'message.assistant' || answer.native_type !== 'response_item:message' ||
      answer.captured !== true || answer.clipped || answer.error || !answer.content?.trim() ||
      child.some((e,i) => i < index && e.kind === 'message.assistant' && e.content === answer.content)) return;
  let completion;
  for (const [i,e] of parent.entries()) {
    if (e.kind !== 'agent.message' || !endpoints(link,e.communication)) continue;
    if (e.native_type !== 'response_item:agent_message' || e.captured !== true || e.clipped || e.error) return;
    if (!e.content?.startsWith('Message Type: FINAL_ANSWER\n')) continue;
    const {author, recipient} = e.communication;
    const header = 'Message Type: FINAL_ANSWER\nTask name: ' + recipient + '\nSender: ' + author + '\nPayload:\n';
    if (completion != null || e.source.offset <= parent[link.result].source.offset ||
        !e.content.startsWith(header) || e.content.slice(header.length) !== answer.content) return;
    completion = i;
  }
  if (completion != null) return {completion, answer:index};
}

function indexItems({edits, checks}) {
  const byRequest = new Map();
  for (const item of [...edits, ...checks]) if (item.outcome) byRequest.set(item.request,item);
  return item => {
    const own = byRequest.get(item?.request);
    if (own && own.result === item.result && own.start === item.start && own.end === item.end) return own;
  };
}

const unknown = (detail, links = []) => ({order:'unknown', detail, links});
const blocked = detail => ({launch:null, completion:null, gaps:[detail], compare:() => unknown(detail)});
const anchor = (index, label, source = 'parent') => ({index, label, source});

// Linear setup per frozen pair, then constant-time comparisons. Only compare
// offsets within one transcript. Neither edge establishes workspace identity.
export function revisionOrder(link, parent, child, {includeContent = false} = {}) {
  if (includeContent !== true) return blocked('Revision order needs --include-content.');
  if ([parent,child].some(h => h.owner_conflict || h.limited || h.diagnostics || h.partial || h.omitted))
    return blocked('Order requires two complete reads.');
  const evidence = requestEvidence(parent.events);
  const p = recordedChecks(parent,{includeContent, evidence}), c = recordedChecks(child,{includeContent});
  if (p.gaps.length || c.gaps.length || !sameDelegationRead(link,parent,child,evidence))
    return blocked('The launch or source identity changed, or the records are unordered. Reload evidence.');

  const launch = link.request;
  const claude = parent.session.agent === 'claude';
  const returned = claude ? (link.returnState === 'completed' ? {completion:link.result} : null) :
    codexReturn(link,parent.events,child.events);
  const completion = returned?.completion ?? null;
  const parentItem = indexItems(p), childItem = indexItems(c);
  const requestedAt = parent.events[launch].source.offset;
  const returnedAt = parent.events[completion]?.source.offset;
  const answeredAt = child.events[returned?.answer]?.source.offset;
  const edges = [anchor(launch,'Launch request'), anchor(link.result,claude && returned ? 'Completed return' : 'Launch receipt')];
  if (returned && !claude) edges.push(anchor(returned.answer,'Final answer','child'),anchor(completion,'Final return'));

  function compare(parentRecord, childRecord) {
    const a = parentItem(parentRecord), b = childItem(childRecord);
    if (!a || !b) return unknown('Both operations need a paired, completed result in their own read.');
    if (a.end < requestedAt)
      return {order:'parent_before', detail:'The parent result precedes the child launch request.', links:edges.slice(0,2)};
    if (completion == null)
      return unknown('The parent result does not precede launch and no verified child return establishes order.', edges.slice());
    if (a.start > returnedAt && (claude || b.end < answeredAt))
      return {order:'child_before', detail:'The child return precedes the parent request.', links:edges.slice()};
    return unknown('The recorded operations may overlap. The launch and return do not establish their order.', edges.slice());
  }
  return {launch, completion, gaps:[], compare};
}
