export function createOutline({document, api, onJump}) {
  const panel = document.getElementById('conversation-outline');
  const list = document.getElementById('outline-prompts');
  const status = document.getElementById('outline-status');
  const more = document.getElementById('outline-more');
  let source = '', generation, cursor = '', complete = false, request = null, reload = false;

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
    setStatus('Finding user prompts…');
    try {
      let page;
      do {
        const params = new URLSearchParams({id: source});
        if (cursor) params.set('cursor', cursor);
        else params.set('kind', 'prompts');
        page = await api(`/api/history?${params}`, controller.signal);
        if (controller.signal.aborted) return;
        cursor = page.next_cursor || '';
      } while (!page.events.length && cursor);
      const firstNewIndex = list.childElementCount;
      for (const prompt of page.events) {
        const item = document.createElement('li');
        const button = document.createElement('button');
        button.type = 'button';
        button.textContent = prompt.content;
        button.addEventListener('click', () => {
          panel.open = false;
          onJump(prompt.prompt_anchor);
        });
        item.append(button);
        list.append(item);
      }
      complete = !cursor;
      more.textContent = 'More prompts';
      if (document.activeElement === more && list.children[firstNewIndex]) {
        list.children[firstNewIndex].firstElementChild.focus();
      }
      more.hidden = complete;
      setStatus(list.childElementCount ? '' : 'No user prompts found in this trace.');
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
