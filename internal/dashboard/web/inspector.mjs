import {prettyContent} from './helpers.mjs';
import {literalObject, nativeOutcome} from './check-evidence.mjs';

// Keep the expanded payload as the source of truth. A collapsed command is
// an excerpt, never a runnable action; line breaks must not join commands.
function excerpt(value, suffix = '') {
  if (typeof value !== 'string' || !value.trim() ||
      /[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\u202a-\u202e\u2066-\u2069]/.test(value)) return;
  const chars = Array.from(value.replace(/\r\n?|\n|\u2028|\u2029/g,' ↵ '));
  const limit = 120 - suffix.length;
  return (chars.length > limit ? chars.slice(0,limit - 1).join('') + '…' : chars.join('')) + suffix;
}

export function toolCardPreview(event, agent, includeContent) {
  if (!['codex','claude'].includes(agent) || event.partial_record || event.inherited || event.checkpoint_replay) return;
  const codex = agent === 'codex';
  if (event.kind === 'tool.result') {
    const outcome = nativeOutcome(event);
    if (!outcome) return {label:'Outcome unknown', kind:'unknown'};
    const label = event.outcome.exit_code != null ? `Exit ${event.outcome.exit_code}` :
      outcome.status === 'failure' ? 'Tool failed' : 'Tool succeeded';
    return {label, kind:outcome.status};
  }
  if (event.kind !== 'tool.requested' || includeContent !== true || event.captured !== true ||
      event.clipped || typeof event.content !== 'string' || event.content.length > 8192) return;
  const name = event.tool;
  if (codex && event.native_type === 'response_item:custom_tool_call' && ['apply_patch','functions.apply_patch'].includes(name)) {
    const lines = event.content.trimEnd().split(/\r?\n/);
    if (lines[0] !== '*** Begin Patch' || lines.at(-1) !== '*** End Patch') return;
    const paths = lines.filter(line => /^\*\*\* (?:Add|Update|Delete) File: .+/.test(line));
    const label = excerpt(paths[0]?.slice(4), paths.length > 1 ? ` (+${paths.length - 1} more)` : '');
    if (label) return {label, kind:'target'};
    return;
  }
  if (event.native_type !== (codex ? 'response_item:function_call' : 'assistant')) return;
  const input = literalObject(event.content);
  if (!input) return;
  if (codex ? ['exec_command','functions.exec_command'].includes(name) : name === 'Bash') {
    if ('cmd' in input && 'command' in input) return;
    const label = excerpt(codex ? input.cmd : input.command);
    if (label) return {label, kind:'command'};
  } else if (!codex && ['Read','Edit','Write','MultiEdit'].includes(name)) {
    const label = excerpt(input.file_path);
    if (label) return {label, kind:'target'};
  }
}

// Use the observer's recorded request reference, never proximity or a reused
// call ID. An embedded excerpt can cover a request outside the current page.
export function inspectTools(events) {
  const rows = events.filter(e => ['tool.requested','tool.started','tool.result'].includes(e.kind) && e.followup_role !== 'child_return');
  const pairs = new Map(), requests = new Map(), results = new Map();
  function collect(map,key,value) {
    if (key) map.set(key,map.has(key) ? null : value);
  }
  for (const e of rows) {
    if (e.kind === 'tool.requested') collect(requests,e.id,e);
    if (e.kind === 'tool.result') collect(results,e.request?.id,e);
  }
  for (const e of rows) {
    const ref = e.request;
    if (e.kind !== 'tool.result' || e.correlation_status !== 'paired' || !ref?.id ||
        !e.call_id || !ref.call_id || ref.call_id !== e.call_id || results.get(ref.id) !== e) continue;
    const req = requests.has(ref.id) ? requests.get(ref.id) : ref;
    if (!req || req.kind !== 'tool.requested' || req.call_id !== e.call_id ||
        [req,ref,e].some(x => x.partial_record || x.checkpoint_replay || x.participant === 'unknown' ||
          (x.participant || '') !== (e.participant || ''))) continue;
    const pair = {request:req,result:e};
    pairs.set(req,pair);
    pairs.set(e,pair);
  }
  const byEvent = new Map(), calls = [];
  for (const event of rows) {
    const pair = pairs.get(event);
    if (pair && byEvent.has(pair.request)) { byEvent.set(event,byEvent.get(pair.request)); continue; }
    const call = pair || (event.kind === 'tool.result' ? {result:event} : {request:event});
    calls.push(call);
    byEvent.set(event,call);
  }
  return {calls,byEvent};
}

export function createInspector({element, provenance, canReveal}) {
  const $ = id => document.getElementById(id);
  const panel = $('inspector'), body = $('inspect-body');
  const narrow = matchMedia('(max-width: 1040px)');
  let rows = [], active = null, selectedEvent, origin, context, byEvent, buttons = new Map();

  function close(focus = false) {
    active = selectedEvent = null;
    if (panel.open) panel.close();
    body.replaceChildren();
    document.querySelectorAll('.inspected').forEach(card => card.classList.remove('inspected'));
    if (focus && origin?.isConnected) origin.focus({preventScroll:true});
    origin = null;
  }

  function section(title,event,missing) {
    const group = element('section','inspect-section');
    group.append(element('h3','',title));
    if (!event) group.append(element('p','inspect-gap',missing));
    else {
      const timestamp = event.time_status === 'source' && event.time ? new Date(event.time).toLocaleTimeString() : 'Time unknown';
      group.append(element('small','',timestamp + ' · ' + (event.native_type || event.kind)));
      if (event.captured) group.append(element('pre','',prettyContent(event.content) || 'Empty content'));
      else group.append(element('p','inspect-gap',canReveal?.() ?
        'Content not captured. Choose Reveal session content to inspect this source.' :
        'Content not captured. For payloads, use a separate local dashboard with --include-content.'));
      if (event.clipped) group.append(element('p','inspect-gap','Only an excerpt was retained.'));
      if (event.gap) group.append(element('p','inspect-gap',event.gap));
      group.append(provenance(event));
    }
    body.append(group);
  }

  function render(call,focus) {
    active = call;
    const {request,result} = call;
    const index = rows.indexOf(call);
    $('inspect-count').textContent = (index+1) + ' / ' + rows.length;
    $('inspect-prev').disabled = !index;
    $('inspect-next').disabled = index === rows.length-1;
    if (!panel.open) {
      if (narrow.matches) panel.showModal();
      else panel.show();
    }
    for (const [event,button] of buttons)
      button.previousElementSibling.classList.toggle('inspected', byEvent.get(event) === call);
    body.replaceChildren();
    const head = element('div','inspect-heading');
    const outcome = result?.outcome;
    head.append(element('div','eyebrow',request && result ? 'Matched pair' : 'Single record'),
      element('h2','',request?.tool || result?.tool || 'Tool event'),
      element('code','',result?.call_id || request?.call_id || 'Call ID unavailable'));
    if (result) {
      const status = outcome?.status || (result.error ? 'Recorded error' : 'Outcome unknown');
      head.append(element('p',result.error ? 'inspect-gap' : 'muted',
        [status,outcome?.exit_code != null ? 'Exit '+outcome.exit_code : '',result.duration_ms != null ? result.duration_ms+' ms recorded gap' : ''].filter(Boolean).join(' · ')));
    }
    if (selectedEvent.participant) head.append(element('p','muted','Participant · '+selectedEvent.participant));
    body.append(head);
    section(request?.kind === 'tool.started' ? 'Execution arguments' : 'Input payload',request,'No unambiguous request link for this result.');
    section('Recorded result',result,'No confirmed result in this view. Check other pages or clear the trace filters.');
    if (focus) {
      body.scrollTop = 0;
      body.focus({preventScroll:true});
      if (!narrow.matches) origin?.previousElementSibling?.scrollIntoView({block:'nearest'});
    }
  }

  function move(step) {
    const next = rows[rows.indexOf(active)+step];
    if (!next) return;
    selectedEvent = buttons.has(next.request) ? next.request : next.result;
    origin = buttons.get(selectedEvent);
    render(next,true);
  }

  $('inspect-close').onclick = () => close(true);
  $('inspect-prev').onclick = () => move(-1);
  $('inspect-next').onclick = () => move(1);
  panel.oncancel = event => { event.preventDefault(); close(true); };
  narrow.addEventListener('change', () => {
    if (!panel.open) return;
    panel.close();
    render(active,true);
  });
  document.addEventListener('keydown', event => {
    if (!panel.open || event.defaultPrevented || event.altKey || event.metaKey || event.ctrlKey ||
        document.querySelector('dialog[open]:not(#inspector)')) return;
    if (event.key === 'Escape') { event.preventDefault(); close(true); }
    if (!panel.contains(event.target) || event.shiftKey) return;
    if (['ArrowLeft','ArrowRight'].includes(event.key)) {
      event.preventDefault();
      move(event.key === 'ArrowRight' ? 1 : -1);
    }
  });
  return {close,
    callID: () => panel.open ? active?.result?.call_id || active?.request?.call_id : undefined,
    reset(events,id,mode) {
      const scope = id + ':' + mode;
      if (scope !== context || !['live','history'].includes(mode)) close();
      context = scope;
      const tools = inspectTools(events);
      rows = tools.calls;
      byEvent = tools.byEvent;
      buttons = new Map();
    },
    row(event,details) {
      if (!byEvent.has(event)) return details;
      // Keep the inspector button outside the summary's disclosure target.
      const wrapper = element('div','inspect-row');
      const button = element('button','inspect-action','Inspect');
      button.setAttribute('aria-controls','inspector');
      button.onclick = click => {
        click.preventDefault(); click.stopPropagation();
        selectedEvent = event;
        origin = button;
        render(byEvent.get(event),true);
      };
      buttons.set(event,button);
      wrapper.append(details,button);
      return wrapper;
    },
    sync() {
      if (!active) return;
      const match = [...buttons.keys()].filter(e => e.id && e.id === selectedEvent.id && e.kind === selectedEvent.kind);
      if (match.length !== 1) return close();
      selectedEvent = match[0];
      origin = buttons.get(selectedEvent);
      const next = byEvent.get(selectedEvent);
      render(next,false);
    }
  };
}
