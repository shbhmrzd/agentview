import {providerName} from './helpers.mjs';
import {shortID} from './conversations.mjs';

const modes = ['history', 'agents', 'metrics', 'live', 'files'];
const limit = 9;
const storageKey = 'agentview.tabs.v1';
const valid = key => typeof key === 'string' && /^[0-9a-f]{32}$/.test(key);

export function parseTabs(data) {
  const tabs = [];
  if (Array.isArray(data?.tabs)) {
    for (const item of data.tabs.slice(0, limit)) {
      if (valid(item?.key) && modes.includes(item.mode) && !tabs.some(t => t.key === item.key))
        tabs.push({key:item.key, mode:item.mode});
    }
  }
  return {tabs, active:tabs.some(t => t.key === data?.active) ? data.active : ''};
}

export function createWorkspace({element, read, open, notice}) {
  const $ = id => document.getElementById(id);
  const native = window.webkit?.messageHandlers?.workspace;
  let initial = window.agentViewTabs;
  if (!native) {
    try { initial = JSON.parse(sessionStorage.getItem(storageKey)); } catch { /* memory only */ }
  }
  const state = parseTabs(initial);
  let signature = '', cursor = 0, choices = [], pending = state.active;
  const palette = $('palette'), input = $('command-input'), list = $('command-list'), kept = $('kept');
  const modifier = /Mac/.test(navigator.platform) ? '⌘' : 'Ctrl+';
  $('commands').querySelector('kbd').textContent = modifier + 'K';

  function save() {
    try {
      if (native) native.postMessage(state);
      else sessionStorage.setItem(storageKey, JSON.stringify(state));
    } catch { notice('Tab changes are only available until this page closes.', 'workspace'); }
  }

  const current = () => {
    const {sessions,selected} = read();
    return sessions.find(s => s.id === selected);
  };
  const source = key => read().sessions.find(s => s.workspace_key === key);
  const label = s => s.title || s.project || providerName(s.agent);
  const detail = s => providerName(s.agent) + ' · ' + shortID(s.session_id || s.id);

  function go(tab) {
    const s = source(tab.key);
    if (!s) return;
    open(s.id, tab.mode);
  }

  function close(tab) {
    const index = state.tabs.indexOf(tab);
    if (index < 0) return;
    const selected = current()?.workspace_key === tab.key;
    state.tabs.splice(index,1);
    if (state.active === tab.key) state.active = '';
    pending = '';
    save();
    const next = state.tabs[index] || state.tabs.at(-1);
    if (selected && next && source(next.key)) go(next);
    refresh();
    (kept.querySelector('[aria-current]') || $('keep')).focus();
  }

  $('keep').onclick = () => {
    const key = current()?.workspace_key;
    if (!valid(key) || state.tabs.some(t => t.key === key) || state.tabs.length >= limit) return;
    state.tabs.push({key, mode:read().mode});
    refresh();
  };

  function refresh() {
    const key = current()?.workspace_key;
    const tab = state.tabs.find(t => t.key === key);
    if (!pending && tab && (state.active !== key || tab.mode !== read().mode)) {
      tab.mode = read().mode;
      state.active = key;
      save();
    }
    const full = state.tabs.length >= limit;
    $('keep').disabled = !valid(key) || !!tab || full;
    $('keep').textContent = tab ? '✓ Kept' : full ? '9 tabs' : '+ Keep tab';
    $('keep').title = full ? 'Close a tab before keeping another' : 'Keep this source and view in a tab';
    const rows = state.tabs.map(t => {
      const s = source(t.key);
      return [t.key, t.mode, s ? label(s) : 'Unavailable', s ? detail(s) : shortID(t.key)];
    });
    const version = JSON.stringify([key,rows]);
    if (version === signature) return;
    signature = version;
    const focus = kept.contains(document.activeElement) ? document.activeElement.id : '';
    kept.replaceChildren();
    for (const [i, saved] of state.tabs.entries()) {
      const [,view,name,info] = rows[i];
      const holder = element('div','kept-tab');
      const pick = element('button','kept-open');
      pick.id = 'open-' + saved.key;
      pick.title = name + ' · ' + info + ' · ' + view + ' · ' + modifier + (i+1);
      pick.disabled = !source(saved.key);
      if (saved === tab) pick.setAttribute('aria-current','page');
      pick.append(element('strong','',name),element('small','',info));
      pick.onclick = () => go(saved);
      const remove = element('button','kept-close','×');
      remove.id = 'close-' + saved.key;
      remove.setAttribute('aria-label','Close tab ' + name + ' · ' + info);
      remove.onclick = () => close(saved);
      holder.append(pick,remove);
      kept.append(holder);
    }
    if (focus) $(focus)?.focus({preventScroll:true});
    kept.querySelector('[aria-current]')?.scrollIntoView({block:'nearest',inline:'nearest'});
  }

  function highlight(n) {
    if (!choices.length) return;
    cursor = (n + choices.length) % choices.length;
    for (const [i,node] of [...list.children].entries()) node.setAttribute('aria-selected',String(i === cursor));
    input.setAttribute('aria-activedescendant',list.children[cursor].id);
    list.children[cursor].scrollIntoView({block:'nearest'});
  }

  function perform(i) {
    const choice = choices[i];
    if (!choice) return;
    palette.close();
    choice.run();
  }

  function search() {
    const words = input.value.toLowerCase().trim().split(/\s+/);
    const matches = text => words.every(word => text.toLowerCase().includes(word));
    choices = [];
    const {sessions, selected} = read();
    const add = (name, hint, run) => choices.push({name,hint,run});
    for (const [id,name,needsSelection] of [
      ['active-nav','Active work'], ['keep','Keep current tab',true], ['attention-open','Needs attention'], ['inv-open','Investigation'],
      ['history-tab','History',true],['files-tab','Files & Diffs',true],['live-tab','Live activity',true],['metrics-tab','Metrics',true],
      ['agents-tab','Agent tree',true],['verification-open','Verification',true],['diagnostics-button','Diagnostics']
    ]) {
      const node = $(id);
      if ((!needsSelection || selected) && !node.disabled && !node.hidden && matches(name))
        add(name,'Command',() => node.click());
    }
    for (const s of sessions) {
      if (choices.length >= 40) break;
      if (!matches([s.title,s.project,s.agent,providerName(s.agent),s.session_id].join(' '))) continue;
      const tab = state.tabs.find(t => t.key === s.workspace_key);
      add(label(s), (tab ? 'Kept · ' : '') + detail(s), () => {
        if (read().sessions.some(row => row.id === s.id && row.workspace_key === s.workspace_key))
          open(s.id,tab?.mode || 'history');
        else notice('That source changed. Search again.');
      });
    }
    list.replaceChildren();
    input.removeAttribute('aria-activedescendant');
    if (!choices.length) list.append(element('p','','No matching source or command'));
    choices.forEach(({name,hint},i) => {
      const row = element('div','command-option');
      row.id = 'command-' + i;
      row.setAttribute('role','option');
      row.append(element('span','',name),element('small','',hint));
      row.onclick = () => perform(i);
      list.append(row);
    });
    highlight(0);
  }

  function show() {
    input.value = '';
    palette.showModal();
    input.focus();
    search();
  }
  $('commands').onclick = show;
  input.oninput = search;
  input.onkeydown = event => {
    if (event.isComposing) return;
    if (event.key === 'Enter') { event.preventDefault(); perform(cursor); }
    if (['ArrowDown','ArrowUp'].includes(event.key)) {
      event.preventDefault();
      highlight(cursor + (event.key === 'ArrowDown' ? 1 : -1));
    }
  };
  document.addEventListener('keydown', event => {
    if (event.isComposing || event.repeat || event.altKey || event.shiftKey ||
        !(event.metaKey || event.ctrlKey) || document.querySelector('dialog:modal')) return;
    if (event.key.toLowerCase() === 'k') { event.preventDefault(); show(); }
    if (native && /^[1-9]$/.test(event.key) && state.tabs[Number(event.key)-1]) {
      event.preventDefault();
      go(state.tabs[Number(event.key)-1]);
    }
  });

  // A cold observer can publish an empty inventory first. Stop waiting as
  // soon as the user interacts so a late source cannot steal their selection.
  const stop = () => { pending = ''; };
  document.addEventListener('pointerdown', stop, {once:true, capture:true});
  document.addEventListener('keydown', stop, {once:true, capture:true});
  return {refresh, restore(menuLink) {
    if (menuLink) stop();
    if (!pending || !source(pending)) return;
    const tab = state.tabs.find(t => t.key === pending);
    stop();
    go(tab);
  }};

}
