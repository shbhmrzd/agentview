const diagnosticLabels = {
  'record.invalid': ['invalid record', 'invalid records'],
  'record.incomplete': ['incomplete record', 'incomplete records'],
  'record.oversized': ['oversized record', 'oversized records'],
  'record.unsupported': ['unsupported entry', 'unsupported entries'],
  'record.excess_blocks': ['record with omitted blocks', 'records with omitted blocks'],
  'record.ownership_unknown': ['entry with unknown ownership', 'entries with unknown ownership'],
};

function counted(n, singular, plural = singular + 's') {
  return `${n} ${n === 1 ? singular : plural}`;
}

function failureEvidence(outcome) {
  if (outcome?.exit_code != null) return `exit ${outcome.exit_code}`;
  if (outcome?.basis === 'native_is_error') return 'tool reported an error';
  if (outcome?.basis?.startsWith('native_script_failed')) return 'script reported failure';
  return 'reported failure';
}

export function createOutline({document, api, onJump}) {
  const panel = document.getElementById('conversation-outline');
  const list = document.getElementById('outline-prompts');
  const coverage = document.getElementById('outline-coverage');
  const status = document.getElementById('outline-status');
  const more = document.getElementById('outline-more');
  let source = '', generation, cursor = '', complete = false, request = null, reload = false;
  let group = null, prompts = 0, failures = 0;
  const diagnostics = new Map();

  function showCoverage(counts) {
    for (const [key, count] of Object.entries(counts || {})) {
      const kind = key.split(':', 1)[0];
      diagnostics.set(kind, (diagnostics.get(kind) || 0) + count);
    }
    const summary = ['Selected trace', counted(failures, 'recorded failure') + (cursor ? ' so far' : '')];
    for (const [kind, count] of diagnostics) {
      summary.push(counted(count, ...(diagnosticLabels[kind] || [kind, kind])));
    }
    summary.push(cursor ? 'More records available' : 'Reached end of snapshot');
    coverage.textContent = summary.join(' · ');
    coverage.hidden = false;
  }

  function jumpButton(anchor) {
    const button = document.createElement('button');
    button.type = 'button';
    button.addEventListener('click', () => {
      panel.open = false;
      onJump(anchor);
    });
    return button;
  }

  function appendEntry(entry) {
    if (entry.prompt_anchor) {
      const item = document.createElement('li');
      item.value = ++prompts;
      const button = jumpButton(entry.prompt_anchor);
      button.textContent = entry.content;
      item.append(button);
      list.append(item);
      group = {item, anchor: entry.prompt_anchor};
      return button;
    }

    if (!entry.failure_anchor) return;
    if (!group || (group.anchor && group.anchor !== entry.parent_prompt_anchor)) {
      const item = document.createElement('li');
      item.className = 'outline-unassigned';
      item.textContent = 'No linked prompt';
      list.append(item);
      group = {item};
    }
    if (!group.list) {
      group.count = document.createElement('div');
      group.count.className = 'outline-failure-count';
      group.list = document.createElement('ul');
      group.list.className = 'outline-failures';
      group.list.setAttribute('aria-label', 'Recorded tool failures');
      group.item.append(group.count, group.list);
    }
    const item = document.createElement('li');
    const button = jumpButton(entry.failure_anchor);
    const label = [entry.tool || 'Tool result', entry.content, entry.workdir && `in ${entry.workdir}`, failureEvidence(entry.outcome)].filter(Boolean).join(' · ');
    const action = document.createElement('span');
    action.className = 'outline-open-result';
    action.textContent = 'Open result';
    button.append(label + ' · ', action);
    item.append(button);
    group.list.append(item);
    group.count.textContent = counted(group.list.childElementCount, 'recorded failure');
    failures++;
    return button;
  }

  function setStatus(message) {
    status.textContent = message;
    status.hidden = !message;
  }

  function cancel() {
    if (!request) return;
    request.abort();
    request = null;
    list.removeAttribute('aria-busy');
    more.removeAttribute('aria-disabled');
    setStatus('');
  }

  function clear() {
    cancel();
    cursor = '';
    complete = false;
    reload = false;
    group = null;
    prompts = 0;
    failures = 0;
    diagnostics.clear();
    coverage.textContent = '';
    coverage.hidden = true;
    list.replaceChildren();
    more.hidden = true;
    setStatus('');
  }

  async function load() {
    if (!source || !panel.open || request || complete) return;
    const controller = new AbortController();
    request = controller;
    list.setAttribute('aria-busy', 'true');
    more.setAttribute('aria-disabled', 'true');
    setStatus('Scanning for prompts and tool failures…');
    try {
      let page;
      let firstNewButton;
      do {
        const params = new URLSearchParams({id: source});
        if (cursor) params.set('cursor', cursor);
        else params.set('kind', 'outline');
        page = await api(`/api/history?${params}`, controller.signal);
        if (controller.signal.aborted) return;
        cursor = page.next_cursor || '';
        for (const entry of page.events) {
          const button = appendEntry(entry);
          firstNewButton ??= button;
        }
        showCoverage(page.diagnostic_counts);
      } while (!page.events.length && cursor);
      complete = !cursor;
      more.textContent = 'Load more';
      if (document.activeElement === more) {
        if (firstNewButton) firstNewButton.focus();
        else if (complete) panel.querySelector('summary').focus();
      }
      more.hidden = complete;
      setStatus(list.childElementCount ? '' : 'No prompts or recorded tool failures found.');
    } catch (error) {
      if (controller.signal.aborted) return;
      reload = error.recovery === 'refresh';
      setStatus(error.message || 'Could not read the conversation outline.');
      more.textContent = reload ? 'Reload outline' : 'Retry';
      more.hidden = false;
    } finally {
      if (request === controller) {
        request = null;
        list.removeAttribute('aria-busy');
        more.removeAttribute('aria-disabled');
      }
    }
  }

  function reset() {
    panel.open = false;
    clear();
  }

  panel.addEventListener('toggle', () => {
    if (!panel.open) cancel();
    else if (!list.childElementCount && more.hidden) load();
  });
  panel.addEventListener('keydown', event => {
    if (event.key === 'Escape' && panel.open) {
      panel.open = false;
      panel.querySelector('summary').focus();
      event.preventDefault();
    }
  });
  panel.addEventListener('focusout', event => {
    if (event.relatedTarget && !panel.contains(event.relatedTarget)) panel.open = false;
  });
  document.addEventListener('pointerdown', event => {
    if (panel.open && !panel.contains(event.target)) panel.open = false;
  });
  more.addEventListener('click', () => {
    if (reload) clear();
    load();
  });
  return {
    update(id, available, nextGeneration) {
      const next = available ? id : '';
      if (next !== source || nextGeneration !== generation) reset();
      source = next;
      generation = nextGeneration;
      panel.hidden = !source;
    },
    reset,
  };
}
