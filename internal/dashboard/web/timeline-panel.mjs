import {timelineDetails} from './timeline-details.mjs';
import {replayHeading} from './coordination-replay.mjs';
import {timelineFrame} from './timeline-frame.mjs';
import {timelineOrder} from './timeline-order.mjs';

function el(tag,text,cls) {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
}

function action(label,click,cls) {
  const button = el('button',label,cls);
  button.onclick = click;
  return button;
}

function laneName(session, lane) {
  return lane === 0 ? 'Parent' : session.context?.agent_path?.split('/').pop() ||
    session.context?.name || session.context?.agent_id || session.session_id;
}

function caption(event) {
  if (event.error || event.outcome?.status === 'failure') return 'Failed';
  if (event.return_state === 'completed') return 'Return';
  if (event.kind === 'tool.result' && event.return_state === 'async_launched') return 'Receipt';
  if (event.kind === 'tool.requested') {
    const op = event.coordination?.operation;
    if (op) return replayHeading(event).replace(' request','');
    const name = event.tool?.split('.').pop();
    if (name === 'exec_command') return 'Shell';
    if (name === 'apply_patch') return 'Patch';
    return name || 'Request';
  }
  return ({'tool.result':'Result','message.user':'User','message.assistant':'Reply',
    'agent.message':'Message','agent.communication':'Message','context.compacted':'Context'})[event.kind] ||
    replayHeading(event);
}

function inspect(pane, step, frame, lanes, provenance, jump) {
  const {lane,index} = step;
  const {events,session} = lanes[lane].history;
  const event = events[index];
  const evidence = timelineDetails(frame,lanes,step);
  const {outcome,communication,coordination} = event;
  const meta = [laneName(session,lane),'Event ' + (index+1),session.session_id];
  if (evidence.attempt) meta.push('Request ' + evidence.attempt);
  pane.replaceChildren(el('p',meta.join(' · '),'tl-meta'),
    el('h3',[evidence.title,event.tool].filter(Boolean).join(' · ')));
  if (communication) pane.append(el('p',(communication.author || 'Unknown sender') + ' → ' +
    (communication.recipient || 'Unknown recipient')));
  if (coordination?.target) pane.append(el('p','Requested target · ' + coordination.target));
  if (outcome) pane.append(el('p',[outcome.status,outcome.exit_code != null ? 'Exit ' + outcome.exit_code : '',
    outcome.basis].filter(Boolean).join(' · ')));
  if (evidence.note) pane.append(el('p',evidence.note));
  const links = el('div',null,'rp-controls tl-links');
  for (const edge of evidence.links) {
    const name = laneName(lanes[edge.lane].history.session,edge.lane);
    const b = action(edge.label + ' · ' + name + ' #' + (edge.index+1),() => jump(edge),'tl-link');
    b.dataset.lane = edge.lane;
    b.dataset.index = edge.index;
    if (edge.lane !== lane) b.classList.add('tl-cross');
    links.append(b);
  }
  if (links.childElementCount) pane.append(links);
  if (event.gap) pane.append(el('p',event.gap,'rp-warning'));
  const text = event.captured ? event.content || '(empty)' : 'Content unavailable';
  pane.append(el('pre',text.slice(0,32768)));
  if (event.clipped || text.length > 32768) pane.append(el('p','Preview truncated.'));
  pane.append(provenance(event));
}

// Each column is one dependency level. A short lane can sit beside a longer
// lane without implying simultaneous execution or a shared wall clock.
export function renderTimeline(host, snapshot, {includeContent,provenance,back}) {
  const {steps,gaps} = timelineOrder(snapshot,{includeContent});
  const {lanes} = snapshot;
  const panel = el('section');
  panel.id = 'agent-timeline';
  const controls = el('div',null,'tl-controls');
  const close = action('Single transcript',back);
  host.replaceChildren(panel);
  if (!steps.length) {
    panel.append(close);
    panel.append(el('p',gaps.join(' '),'rp-warning'));
    close.focus();
    return;
  }
  const slider = el('input');
  slider.type = 'range';
  slider.min = 1;
  slider.max = steps.length;
  slider.setAttribute('aria-label','Timeline step');
  const position = el('output');
  const prev = action('Previous step',() => reveal(cursor-1));
  const next = action('Next step',() => reveal(cursor+1));
  controls.append(action('Start timeline',() => reveal(1)),prev,slider,position,next,
    action('Show full timeline',() => reveal(steps.length)),close);
  const heading = el('div',null,'tl-head');
  const count = el('strong');
  heading.append(count,el('span','Columns show dependency order. Events in a column may be independent. Timing is unknown.'));
  const chart = el('div',null,'tl-chart');
  const detail = el('section',null,'tl-inspector');
  detail.tabIndex = -1;
  const warnings = el('details',null,'tl-gaps');
  warnings.append(el('summary','Evidence gaps · ' + gaps.length), ...gaps.map(gap => el('p',gap)));
  panel.append(controls,heading,chart,detail);
  let cursor, frame, selected;
  const names = lanes.map(({history},lane) => laneName(history.session,lane));
  const buttons = lanes.map(() => []);
  const axis = el('div',null,'tl-axis');
  axis.append(el('strong','Agent · Level','tl-agent'));
  const tracks = lanes.map(() => el('div',null,'tl-lane'));
  const locations = lanes.map(() => []);
  for (const step of steps) locations[step.lane][step.index] = step;
  const eventAt = step => lanes[step.lane].history.events[step.index];
  function select(step,focus = false) {
    if (!frame.visible(step)) return;
    const button = buttons[step.lane][step.index];
    selected?.setAttribute('aria-pressed','false');
    selected = button;
    selected.setAttribute('aria-pressed','true');
    inspect(detail,step,frame,lanes,provenance,edge => select(locations[edge.lane][edge.index],true));
    if (focus) button.focus({preventScroll:true});
    button.scrollIntoView({block:'nearest',inline:'nearest'});
  }

  function show(step) {
    const {lane,index,level} = step;
    const track = tracks[lane];
    if (!track.isConnected) {
      const meta = el('div',null,'tl-agent');
      const owner = lanes[lane].parent;
      meta.append(el('strong',names[lane]),el('small','Lane ' + (lane+1) + (owner == null ? '' : ' · from ' + (owner+1))));
      meta.title = names[lane];
      track.replaceChildren(meta);
      const next = tracks.find((other,i) => i > lane && other.isConnected);
      chart.insertBefore(track,next || null);
    }
    const event = eventAt(step);
    const b = action(null,() => select(step),'tl-event');
    b.dataset.lane = lane;
    b.dataset.index = index;
    b.style.gridColumn = String(level+2);
    b.dataset.kind = event.error || event.outcome?.status === 'failure' ? 'failure' :
      event.coordination || event.communication || event.return_state ? 'coordination' : 'record';
    b.setAttribute('aria-pressed','false');
    b.title = names[lane] + ' · Event ' + (index+1) + ' · ' + replayHeading(event) + (event.tool ? ' · ' + event.tool : '');
    b.setAttribute('aria-label',b.title);
    b.append(el('small',String(index+1)),el('span',caption(event)));
    buttons[lane][index] = b;
    track.append(b);
  }

  function reveal(n) {
    if (n < 1 || n > steps.length) return;
    const old = cursor || 0;
    cursor = n;
    slider.value = n;
    position.textContent = n + ' / ' + steps.length;
    prev.disabled = n === 1;
    next.disabled = n === steps.length;
    frame = timelineFrame(steps,n);
    if (!old) chart.append(axis);
    const last = steps[n-1];
    while (axis.children.length > last.level+2) axis.lastChild.remove();
    while (axis.children.length < last.level+2) axis.append(el('span',String(axis.children.length)));
    for (let i = old-1; i >= n; i--) {
      const {lane,index} = steps[i];
      buttons[lane][index].remove();
      buttons[lane].pop();
      if (index === 0) tracks[lane].remove();
    }
    for (let i = old; i < n; i++) show(steps[i]);
    const total = frame.lengths.filter(Boolean).length;
    count.textContent = total + (total === 1 ? ' agent' : ' agents') + ' · ' + n + (n === 1 ? ' event revealed' : ' events revealed');
    // Omission notes can disclose later returns. Show them at the end only.
    if (n === steps.length && gaps.length) heading.after(warnings);
    else warnings.remove();
    select(!old ? steps.find(step => eventAt(step).error || eventAt(step).outcome?.status === 'failure') || last : last);
  }
  slider.oninput = () => reveal(Number(slider.value));
  reveal(steps.length);
  slider.focus({preventScroll:true});
}
