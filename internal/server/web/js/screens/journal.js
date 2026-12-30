// Журнал: все измеренные машины. Работа попадает сюда сама, когда уступает
// место следующей; здесь её открывают, чтобы напечатать протокол ещё раз,
// сравнить или измерить ту же машину заново.

import { api, openJob, toast, h, $, $$ } from '../state.js';
import { esc, statusText, fmtDay as day } from '../fmt.js';
import { GLYPH } from '../widgets.js';
import { t, lang } from '../i18n.js';
import { go } from '../app.js';

let root, jobs = [], more = 0, query = '';

export function mount(el) {
  root = el;
  root.innerHTML = `
    <h1>${t('Журнал')}</h1>
    <p class="lede">${t('Каждая измеренная машина остаётся здесь сама — с показаниями, снимками «до» и «после» и номером. Откройте, чтобы напечатать протокол ещё раз или измерить машину заново. Журнал хранится только на этом компьютере.')}</p>
    <div class="search-row"><input type="search" id="jq" placeholder="${esc(t('Номер, машина или исполнитель'))}" aria-label="${esc(t('Поиск в журнале'))}"></div>
    <div id="jlist" class="jlist"></div>`;
  $('#jq', root).oninput = e => { query = e.target.value; render(); };
}

export async function show() {
  try {
    const r = await api('/api/jobs');
    jobs = r.jobs || [];
    more = r.more || 0;
    render();
  } catch (e) { toast(e.message, true); }
}

// Номер пишут то русскими буквами, то латинскими — на нём только те, что
// выглядят одинаково. Найтись он должен в любом случае.
const TWINS = { a: 'а', b: 'в', e: 'е', k: 'к', m: 'м', h: 'н', o: 'о', p: 'р', c: 'с', t: 'т', y: 'у', x: 'х' };
const plain = s => String(s || '').toLowerCase().replace(/ё/g, 'е').replace(/\s+/g, '').replace(/[abekmhopctyx]/g, c => TWINS[c]);

function render() {
  const box = $('#jlist', root);
  const words = query.trim().split(/\s+/).map(plain).filter(Boolean);
  // Номер ищут и с пробелами, и без: «а 123 вс» — это «А123ВС».
  const list = jobs.filter(j => {
    const text = plain([j.vehicle, j.plate, j.who, j.odo, day(j.updated)].join(' '));
    return text.includes(plain(query)) || words.every(w => text.includes(w));
  });
  $('.search-row', root).classList.toggle('hidden', jobs.length < 2);
  if (!jobs.length) {
    box.innerHTML = `<div class="panel"><h2>${t('Пока пусто')}</h2>
      <p class="muted">${t('Журнал заполняется сам: измерьте машину, нажмите «Новый автомобиль» — и прежняя окажется здесь.')}</p>
      <div class="actions"><button class="btn primary" id="jGo">${t('К замеру')}</button></div></div>`;
    $('#jGo', box).onclick = () => go('measure');
    return;
  }
  box.innerHTML = '';
  for (const j of list) box.append(row(j));
  if (!list.length) box.append(h(`<p class="muted">${t('Ничего не нашлось.')}</p>`));
  else if (more && !query) box.append(h(`<p class="muted small">${t('Показаны последние записи; более старых — ещё {n}. Они лежат в папке данных программы, в подпапке jobs.', { n: more })}</p>`));
}

const time = s => new Date(s).toLocaleTimeString(lang === 'en' ? 'en-GB' : 'ru-RU', { hour: '2-digit', minute: '2-digit' });

const verdict = (name, st) => (st ? `<span class="jv ${st}">${name}: ${GLYPH[st] ? `<b aria-hidden="true">${GLYPH[st]}</b> ` : ''}${statusText(st)}</span>` : '');

function row(j) {
  const title = j.vehicle || t('Автомобиль не выбран');
  const el = h(`<article class="jrow${j.current ? ' current' : ''}">
    <div class="jdate"><b>${esc(day(j.updated))}</b><span>${esc(time(j.updated))}</span></div>
    <div class="jcar"><b>${esc(title)}</b>
      <span>${[j.plate && `<span class="plate">${esc(j.plate)}</span>`, j.odo && esc(t('{n} км', { n: j.odo })), j.who && esc(j.who)].filter(Boolean).join(' · ')}</span></div>
    <div class="jres">${verdict(t('До'), j.before) + verdict(t('После'), j.after) || `<span class="jv">${t('без снимков')}</span>`}</div>
    <div class="jact">
      ${j.current ? `<button class="btn small" data-a="open">${t('Сейчас на экране')}</button>` : `<button class="btn small primary" data-a="open">${t('Открыть')}</button>`}
      <button class="btn small" data-a="again">${t('Измерить снова')}</button>
      ${j.current ? '' : `<button class="btn small danger" data-a="del" title="${esc(t('Удалить из журнала'))}" aria-label="${esc(t('Удалить из журнала'))}: ${esc(title)}">✕</button>`}
    </div></article>`);
  $$('[data-a]', el).forEach(b => b.onclick = () => act(b.dataset.a, j));
  return el;
}

async function act(what, j) {
  try {
    if (what === 'open') {
      if (!j.current) await openJob(j.id);
      go(j.before || j.after ? 'report' : 'live');
    } else if (what === 'again') {
      await openJob(j.id, true);
      go('prep');
      toast(t('Та же машина, новый замер. Прежний остался в журнале.'));
    } else {
      if (!confirm(t('Удалить из журнала «{name}», {date}? Вернуть запись будет нельзя.', { name: [j.vehicle || t('Автомобиль не выбран'), j.plate].filter(Boolean).join(', '), date: day(j.updated) }))) return;
      await api('/api/jobs/' + encodeURIComponent(j.id), { method: 'DELETE' });
      await show();
    }
  } catch (e) { toast(e.message, true); }
}
