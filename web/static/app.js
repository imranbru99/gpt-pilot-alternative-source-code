(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  $$('[data-toggle]').forEach(b => b.onclick = () => document.getElementById(b.dataset.toggle).classList.toggle('open'));
  $$('[data-submit]').forEach(s => s.onchange = () => s.form.submit());
  $$('[data-print]').forEach(b => b.onclick = () => print());
  const sent = new WeakMap();
  document.addEventListener('submit', e => {
    const b = e.submitter, f = e.target; if (b && b.dataset.confirm && !confirm(b.dataset.confirm)) return e.preventDefault();
    if (e.defaultPrevented || f.getAttribute('method') !== 'post') return;
    const what = [b?.getAttribute('formaction') || f.getAttribute('action'), ...[...new FormData(f)].map(([k, v]) => k + '=' + (v.name ?? v)), b?.name, b?.value].join('\n');
    if (sent.get(f) === what) return e.preventDefault(); // a double click sends the same form only once
    setTimeout(() => { if (!e.defaultPrevented) { sent.set(f, what); setTimeout(() => sent.delete(f), 10000); } });
  });
  const links = $$('aside nav a').filter(a => location.pathname === a.pathname || (!['/app', '/admin'].includes(a.pathname) && location.pathname.startsWith(a.pathname + '/')));
  if (links.length) links.at(-1).classList.add('on');
  if (document.body.classList.contains('app')) {
    const es = new EventSource('/app/live'); window.live = es;
    addEventListener('pagehide', () => es.close()); addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
    es.addEventListener('notification', e => {
      const d = JSON.parse(e.data), u = $('#unread'); u.hidden = false; u.textContent = +(u.textContent || 0) + 1;
      const t = document.createElement('a'); t.className = 'toast'; t.textContent = d.title; t.href = d.href || '/app/notifications'; document.body.append(t); setTimeout(() => t.remove(), 6000);
    });
  }
})();
(() => {
  // the tab of the page one is on
  const here = location.pathname.replace(/\/(file|edit)$/, '/files').replace(/\/compare$/, '/states'), tabs = [...document.querySelectorAll('.tabs a')].filter(a => here === a.pathname || here.startsWith(a.pathname + '/'));
  if (tabs.length) tabs.at(-1).classList.add('on');
  const pat = document.getElementById('pattern'), plan = document.getElementById('planform');
  if (pat) pat.onchange = () => { const o = pat.selectedOptions[0]; for (const k of ['title', 'aim', 'proof']) if (o.dataset[k]) plan.elements[k].value = o.dataset[k]; };
  // how many places are chosen
  const form = document.getElementById('decide'), out = document.getElementById('chosen');
  if (form && out) { const show = () => { out.textContent = form.querySelectorAll('[name=part]:checked').length + ' chosen'; }; form.addEventListener('change', show); show(); }
})();
(() => {
  // a page about a project follows what others do, but never while somebody is writing or choosing
  const bar = document.querySelector('[data-project]'), box = document.querySelector('[data-live]'); if (!bar || !window.live) return;
  let wait, touched = false; const id = bar.dataset.project;
  document.querySelector('main').addEventListener('input', () => { touched = true; });
  const busy = () => touched || [...document.querySelectorAll('details[open]')].length > 0 || !getSelection().isCollapsed || box && box.contains(document.activeElement) && document.activeElement !== document.body;
  window.live.addEventListener('project', e => {
    if (String(JSON.parse(e.data).id) !== id) return;
    clearTimeout(wait); wait = setTimeout(async () => {
      if (box && !busy()) {
        try {
          const r = await fetch(location.href); if (!r.ok) throw 0;
          const d = new DOMParser().parseFromString(await r.text(), 'text/html').querySelector('[data-live]');
          if (d && !busy()) { box.innerHTML = d.innerHTML; return; }
        } catch {}
      }
      if (document.querySelector('.fresh')) return;
      const b = document.createElement('button'); b.className = 'btn fresh'; b.textContent = 'This project has changed. Show the new state'; b.onclick = () => location.reload(); document.body.append(b);
    }, 500);
  });
})();
(() => {
  // text that was typed is not lost by a wrong click
  const form = document.querySelector('form[data-guard]'); if (!form) return;
  let sent = false; form.addEventListener('submit', () => { sent = true; });
  addEventListener('beforeunload', e => { if (!sent && [...form.querySelectorAll('input:not([type=hidden]),textarea')].some(x => x.value !== x.defaultValue)) e.preventDefault(); });
})();
