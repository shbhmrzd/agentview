import {revisionReview} from './revision-comparison.mjs';

const outcomes = {passed:'Passed',failed:'Failed',cached:'Cached',empty:'No tests',unknown:'Inconclusive'};
const relations = {
  'at-revision':'Matching Git observations', 'different-revision':'Different commit',
  'other-agent':'Same commit · separate agent', 'different-directory':'Different directory',
  'before-edit':'Before edit', 'after-edit':'After edit', 'later-edit':'After a later edit',
  dirty:'Dirty working copy', 'dirty-target':'Selected status was dirty', changed:'Commit changed',
  'order-unknown':'Order unknown', 'missing-directory':'Directory unknown', unobserved:'Revision unknown',
};
const role = source => source === 'parent' ? 'Parent' : 'Child';
const gitLabel = item => item.oid.slice(0,12) + (item.dirty ? ' · dirty' : ' · clean');

function label(target, linked) {
  const name = target.kind === 'edit' ? 'Edit' : 'Git ' + gitLabel(target.item);
  return [linked ? role(target.source) : 'This agent',name,'Event ' + (target.item.request+1),target.dir || 'Directory unknown'].join(' · ');
}

function el(tag, text, cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

function attempt(row, target, showRecords, linked) {
  const {source,check,dir,relation,outcome,pair} = row;
  const entry = el('details',null,'revision-check');
  entry.dataset.relation = relation;
  entry.dataset.outcome = outcome;
  const header = el('summary');
  const crossed = target && target.source !== source;
  const title = el('span',check.command,'revision-command');
  const location = [linked ? role(source) : 'This agent', dir || 'Directory unknown','Attempt ' + row.attempt];
  if (row.recheckedBy) location.push('Rechecked by attempt ' + row.recheckedBy);
  title.append(el('small',location.join(' · ')));
  header.append(el('span',outcomes[outcome],'revision-outcome'),title,
    el('span',relations[relation],'revision-relation'));
  entry.append(header);
  if (crossed && ['after-edit','before-edit'].includes(relation)) {
    header.lastChild.textContent += ' · order only';
  }
  if (pair) entry.append(el('p','Git before and after · ' + gitLabel(pair.before) + ' → ' + gitLabel(pair.after),'revision-git'));
  // Delay payloads and provenance until the user expands this exact attempt.
  entry.ontoggle = () => {
    if (!entry.open) return;
    entry.ontoggle = null;
    const body = el('div',null,'revision-evidence');
    body.append(el('p',[check.runner, 'Scope ' + check.target,check.run,check.outcome?.basis || 'Outcome unavailable',
      'Request ' + (check.request + 1)].filter(Boolean).join(' · ')));
    if (row.detail) body.append(el('p',row.detail));
    if (crossed) body.append(el('p','This comparison cannot establish that both agents used the same working copy.'));
    if (relation === 'unobserved') body.append(el('p','A revision match needs a complete Git status immediately before and after the check in the same directory.'));
    if (outcome === 'unknown') body.append(el('p','A conclusive result needs a supported test summary and a consistent, complete tool response.'));
    showRecords(body,row.links,true);
    entry.append(body);
  };
  return entry;
}

function display(panel, parent, child, link, records, replay) {
  const model = revisionReview(parent,child,link,{includeContent:true});
  if (model.gaps.length) {
    panel.append(el('p',model.gaps.join(' '),'verification-warning'));
    return;
  }
  function showRecords(body,links,expand) {
    for (const {source,label,index} of links) {
      records(body,[{index,label:(link ? role(source) : 'This agent') + ' · ' + label}],source === 'parent' ? parent : child,expand);
    }
  }
  const controls = el('div',null,'revision-controls');
  const picker = el('select');
  picker.setAttribute('aria-label','Compare with');
  for (const [index,target] of model.targets.entries()) picker.add(new Option(label(target,link),String(index)));
  if (model.targets.length) controls.append(el('strong','Compare with'),picker);
  if (link) {
    const button = el('button','Replay coordination');
    button.onclick = () => replay(parent.session);
    controls.append(button);
  }
  const context = el('div',null,'revision-context');
  const count = el('strong');
  count.setAttribute('aria-live','polite');
  const list = el('div',null,'revision-list');
  const more = el('button','Show more attempts');
  panel.append(controls,context,count,list,more);

  function render() {
    const index = Number(picker.value);
    const target = model.targets[index];
    const rows = model.select(index);
    context.replaceChildren();
    if (target) {
      const selected = el('details',null,'revision-selected');
      selected.append(el('summary',target.kind === 'edit' ? 'Inspect the selected edit' : 'Inspect Git status · ' + target.item.oid));
      showRecords(selected,target.links,false);
      context.append(selected);
    }
    const method = target?.item.dirty ? 'The selected working copy had changes. A commit alone cannot identify those files.' :
      target?.kind === 'git' ?
      'A match means the same agent recorded the selected clean commit before and after a check. Ignored files and changes between observations can be missed.' :
      target ? 'Before and after describe recorded order only. A later pass can recheck the same command in that agent’s directory.' :
      'No successful edit or supported Git status was recorded. You can still inspect individual checks.';
    context.append(el('p',method + ' Another agent may have worked in a separate copy or edited concurrently.'));
    count.textContent = rows.length ? rows.length + (rows.length === 1 ? ' attempt' : ' attempts') +
      ' · Grouped by agent, directory and command' : 'No supported test attempts in these records';
    list.replaceChildren();
    let cursor = 0;
    function page() {
      const end = Math.min(cursor+30,rows.length);
      while (cursor < end) list.append(attempt(rows[cursor++],target,showRecords,link));
      more.hidden = cursor >= rows.length;
    }
    more.onclick = page;
    page();
  }
  picker.onchange = render;
  render();
}

// Keep findings mounted so their selection, scroll and filters survive.
// Comparing an already loaded pair never requests a second transcript read.
export function addRevisionView(findings, parent, child, link, records, replay) {
  const wrapper = el('div');
  const nav = el('div',null,'revision-nav');
  const overview = el('button','Findings'), compare = el('button','Workspace revisions');
  nav.append(overview,compare);
  const panel = el('section');
  panel.id = 'revision-panel';
  function select(active) {
    overview.setAttribute('aria-pressed',String(!active));
    compare.setAttribute('aria-pressed',String(active));
    findings.hidden = active;
    panel.hidden = !active;
    if (active && !panel.childElementCount) display(panel,parent,child,link,records,replay);
  }
  overview.onclick = () => select(false);
  compare.onclick = () => select(true);
  wrapper.append(nav,findings,panel);
  select(false);
  return wrapper;
}
