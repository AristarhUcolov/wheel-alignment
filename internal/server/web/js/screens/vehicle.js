// Шаг 1: автомобиль — поиск, тип подвески, обод и колея.

import { state, on, api, updateSession, toast, h, $, $$ } from '../state.js';
import { esc, fmtDM, parseNum } from '../fmt.js';
import { t } from '../i18n.js';
import { go, startNewCar } from '../app.js';
import { openModal } from '../modal.js';
import { prefs, rememberVehicle } from '../prefs.js';
import { rimInput, bindRim, syncRim, awaited } from '../rim.js';

let root, suspList = null, klass = '', make = null, makes = null, guidance = null, timer;
let drawn = ''; // что сейчас нарисовано в карточке машины
let keepSearch = false; // следующую машину уже выбрали из этого списка

const CLASSES = () => [
  ['', t('Все')], ['car', t('Легковые')], ['suv', t('Внедорожники')], ['lcv', t('Фургоны, LCV')], ['truck', t('Грузовые')], ['bus', t('Автобусы')],
];

export function mount(el) {
  root = el;
  root.innerHTML = `
    <div class="vgrid">
      <div>
        <h1>${t('Выберите автомобиль')}</h1>
        <p class="lede">${t('Введите марку и модель — по-русски или латиницей. Если модели нет, возьмите ориентир по классу ниже и укажите тип подвески: советы по регулировке зависят прежде всего от конструкции.')}</p>
        <div class="search-row" role="search">
          <input type="search" id="vq" placeholder="${esc(t('например: Волга 3110, ГАЗель, ВАЗ 2107, Нива'))}" aria-label="${esc(t('Марка и модель'))}" autocomplete="off">
          <input type="text" inputmode="numeric" data-num id="vy" class="year" placeholder="${esc(t('Год'))}" aria-label="${esc(t('Год выпуска'))}" min="1900" max="2100">
        </div>
        <div class="chips" id="vclass" role="group" aria-label="${esc(t('Класс'))}">${CLASSES().map(([k, n]) => `<button class="chip" data-c="${k}" aria-pressed="${k === '' ? 'true' : 'false'}">${n}</button>`).join('')}</div>
        <p class="vhint"><button class="linklike" id="vToGuid">${t('Моей модели нет — взять ориентир по классу ↓')}</button></p>
        <div class="chips hidden" id="vmake"></div>
        <div id="vbrowse"></div>
        <div class="cards" id="vres" aria-live="polite"></div>
        <h2 id="vGuidHead" tabindex="-1">${t('Модели нет в базе?')}</h2>
        <p class="lede" style="margin-bottom:6px">${t('Возьмите ориентир по классу — программа покажет, насколько углы далеки от разумных для такой конструкции. Это не заводские данные: найдя их в руководстве, внесите их кнопкой «Внести допуски».')}</p>
        <div class="cards" id="vguid"></div>
      </div>
      <div id="vdetail"></div>
    </div>`;
  const q = $('#vq', root), y = $('#vy', root);
  q.oninput = y.oninput = () => { clearTimeout(timer); timer = setTimeout(search, 160); };
  $$('#vclass .chip', root).forEach(b => b.onclick = () => { setClass(b.dataset.c); search(); });
  $('#vToGuid', root).onclick = () => {
    const hd = $('#vGuidHead', root);
    hd.scrollIntoView({ behavior: 'smooth', block: 'start' });
    hd.focus({ preventScroll: true });
  };
  on('session', renderDetail);
  on('job', () => { if (!keepSearch) clearSearch(); });
  loadSusp().then(renderDetail);
  search();
}

export function show() {
  renderDetail();
  // Поле поиска — сразу в фокус, если поверх не открыто приветствие.
  setTimeout(() => { if (!document.querySelector('.modal-back')) $('#vq', root).focus(); }, 50);
}

async function loadSusp() {
  if (!suspList) suspList = await api('/api/suspensions');
  return suspList;
}

function badgeFor(s) {
  const b = [`<span class="badge ${esc(s.source_kind)}">${esc(s.source_label)}</span>`];
  if (s.local) b.unshift(`<span class="badge local">${t('мои данные')}</span>`);
  if (s.class_name) b.push(`<span class="badge">${esc(s.class_name)}</span>`);
  return b.join('');
}

function suspName(id) {
  if (!suspList || !id) return '';
  const s = suspList.all.find(x => x.id === id);
  return s ? s.name : id;
}

function card(s) {
  const title = s.source_kind === 'class_guidance' ? s.model : s.title;
  const susp = [s.front_suspension && t('перед: {name}', { name: suspName(s.front_suspension) }),
    s.rear_suspension && t('зад: {name}', { name: suspName(s.rear_suspension) })].filter(Boolean).join(' · ');
  const el = h(`<button class="vcard" aria-pressed="${state.session && state.session.vehicle && state.session.vehicle.id === s.id ? 'true' : 'false'}">
      <span class="t">${esc(title)}</span>
      <span class="badges">${badgeFor(s)}</span>
      <span class="m">${esc(susp || s.notes || '')}</span>
    </button>`);
  el.classList.toggle('sel', !!(state.session && state.session.vehicle && state.session.vehicle.id === s.id));
  el.onclick = () => choose(s.id);
  return el;
}

function setClass(c) {
  klass = c;
  $$('#vclass .chip', root).forEach(x => x.setAttribute('aria-pressed', x.dataset.c === c ? 'true' : 'false'));
}

// Другая работа на экране: прежний запрос к ней не относится.
function clearSearch() {
  clearTimeout(timer);
  $('#vq', root).value = $('#vy', root).value = '';
  setClass('');
  setMake(null);
}

// Фильтр по марке — плашкой над списком, с крестиком.
function setMake(m) {
  make = m;
  const box = $('#vmake', root);
  box.classList.toggle('hidden', !m);
  box.innerHTML = m ? `<button class="chip make-on" id="vmakeX" aria-label="${esc(t('Убрать фильтр по марке {name}', { name: m.name }))}">${esc(t('Марка: {name}', { name: m.name }))} ✕</button>` : '';
  if (m) $('#vmakeX', box).onclick = () => { setMake(null); $('#vq', root).focus(); };
  search();
}

// Без запроса — не случайный список, а марки по регионам и недавние машины:
// так находит свою машину и тот, кто не знает, как пишется её название.
async function browse(my) {
  const box = $('#vbrowse', root);
  if (!makes) {
    try { makes = await api('/api/specs/makes'); } catch { makes = []; }
  }
  let recentList = [];
  if (prefs.recent && prefs.recent.length) {
    try { recentList = (await api('/api/specs/search?ids=' + encodeURIComponent(prefs.recent.join(',')))).results; } catch { /* без недавних */ }
  }
  await loadSusp();
  if (my !== seq) return; // пока грузили, человек уже начал вводить
  const regions = [];
  for (const m of makes) {
    let r = regions.find(x => x.id === m.region);
    if (!r) { r = { id: m.region, name: m.region_name, list: [] }; regions.push(r); }
    r.list.push(m);
  }
  const recent = recentList.length ? `<h3>${t('Недавние')}</h3><div class="cards" id="vrecent"></div>` : '';
  box.innerHTML = `<div class="makes">${recent}
    <h3>${t('Марки — выберите или начните вводить название')}</h3>
    ${regions.map(r => `<h3>${esc(r.name)}</h3><div class="make-grid">${r.list.map(m =>
      `<button class="make-btn" data-make="${esc(m.key)}" aria-label="${esc(t('{name}: записей {n}', { name: m.name, n: m.count }))}">${esc(m.name)}<span>${m.count}</span></button>`).join('')}</div>`).join('')}
  </div>`;
  const rb = $('#vrecent', box);
  if (rb) recentList.forEach(s => rb.append(card(s)));
  $$('[data-make]', box).forEach(b => b.onclick = () => {
    const m = makes.find(x => x.key === b.dataset.make);
    setMake(m);
  });
}

let seq = 0;

async function search() {
  const my = ++seq;
  const q = $('#vq', root).value.trim();
  const y = $('#vy', root).value.trim();
  const res = $('#vres', root);
  const br = $('#vbrowse', root);
  if (!q && !y && !klass && !make) {
    res.replaceChildren();
    await browse(my);
    if (!guidance) {
      try { guidance = (await api('/api/specs/search?q=')).guidance || []; } catch { guidance = []; }
    }
    if (my === seq) showGuidance(guidance);
    return;
  }
  let data;
  try {
    data = await api(`/api/specs/search?q=${encodeURIComponent(q)}&year=${encodeURIComponent(y)}&class=${encodeURIComponent(klass)}&make=${encodeURIComponent(make ? make.key : '')}`);
  } catch (e) { toast(e.message, true); return; }
  await loadSusp();
  if (my !== seq) return;
  br.innerHTML = '';
  res.replaceChildren();
  if (!data.results.length) {
    res.append(h(`<p class="muted">${q ? t('Ничего не найдено. Попробуйте другое написание — или возьмите ориентир по классу ниже.') : t('В базе нет записей этого класса.')}</p>`));
  }
  data.results.forEach(s => res.append(card(s)));
  guidance = data.guidance || [];
  showGuidance(guidance);
}

function showGuidance(list) {
  const g = $('#vguid', root);
  g.replaceChildren();
  list.forEach(s => g.append(card(s)));
}

async function choose(id) {
  const ss = state.session || {};
  const f = state.frame;
  const measured = !ss.sim_running && (ss.has_before || ss.has_after || (f && f.measured > 0) || awaited());
  if (measured && ss.vehicle && ss.vehicle.id !== id) askSame(id, ss.vehicle);
  else set(id);
}

async function set(id) {
  try {
    await updateSession({ spec_id: id });
    rememberVehicle(id);
    $$('.vcard', root).forEach(c => c.classList.remove('sel'));
    search();
  } catch (e) { toast(e.message, true); }
}

// На экране уже есть замеры, а выбрали другую машину: уточнили поколение —
// замеры те же, а допуски новые; или приехала следующая — тогда прежняя уходит
// в журнал. Угадывать нельзя: чужие углы под новым именем — это враньё в
// протоколе.
function askSame(id, was) {
  const name = was.source_kind === 'class_guidance' ? t('Ориентир по классу: {model}', { model: was.model }) : was.title;
  openModal(t('Это та же машина?'), (body, close) => {
    body.append(h(`<div>
      <p>${t('На экране уже есть замеры — «{name}».', { name: esc(name) })}</p>
      <div class="choice-grid">
        <button class="choice" data-a="same"><b>${t('Та же, уточняю модель')}</b><span>${t('Замеры останутся, допуски и советы станут от новой записи.')}</span></button>
        <button class="choice" data-a="new"><b>${t('Другая машина')}</b><span>${t('Прежняя уйдёт в журнал со всеми замерами, начнётся новая работа.')}</span></button>
      </div></div>`));
    $('[data-a="same"]', body).onclick = () => { close(); set(id); };
    $('[data-a="new"]', body).onclick = async () => {
      close();
      keepSearch = true;
      try { await startNewCar(); await set(id); } finally { keepSearch = false; }
    };
  });
}

// ── Карточка выбранного автомобиля ───────────────────────────────────

function specTable(spec) {
  if (!spec) return '';
  const row = (name, r) => r ? `<tr><td>${name}</td><td class="v">${fmtDM(r.min)}</td><td class="v">${fmtDM(r.nominal)}</td><td class="v">${fmtDM(r.max)}</td></tr>` : '';
  const f = spec.front, r = spec.rear;
  const body = [
    row(t('Развал, перед'), f.camber), row(t('Кастер, перед'), f.caster), row(t('Попер. наклон оси'), f.sai),
    row(t('Схождение Σ, перед'), f.total_toe), row(t('Развал, зад'), r.camber), row(t('Схождение Σ, зад'), r.total_toe),
  ].join('');
  if (!body) return '';
  return `<table class="params" style="margin-top:10px">
    <thead><tr><th>${t('Параметр')}</th><th>${t('мин')}</th><th>${t('номинал')}</th><th>${t('макс')}</th></tr></thead><tbody>${body}</tbody></table>`;
}

function suspSelect(id, axle, current) {
  const list = suspList ? suspList[axle] : [];
  return `<select id="${id}">
    <option value=""${!current ? ' selected' : ''}>${t('Не знаю / другая')}</option>
    ${list.filter(s => s.id).map(s => `<option value="${esc(s.id)}"${s.id === current ? ' selected' : ''}>${esc(s.name)}</option>`).join('')}
  </select>`;
}

function renderDetail() {
  const box = $('#vdetail', root);
  if (!box) return;
  const ss = state.session;
  const html = detail(ss);
  if (html !== drawn) {
    // Перерисовать — значит отобрать поле у того, кто в нём печатает: он допишет,
    // уйдёт из поля, тогда и перерисуем.
    const at = document.activeElement, inside = at && box.contains(at);
    if (inside && at.matches('input')) {
      at.addEventListener('blur', () => setTimeout(renderDetail), { once: true });
      return;
    }
    box.innerHTML = drawn = html;
    bindDetail(box);
    const again = inside && at.id && $('#' + at.id, box);
    if (again) again.focus({ preventScroll: true });
  }
  if (!ss || !ss.vehicle) return;
  syncRim(box);
  for (const [id, mm] of [['#vTF', ss.track_front_mm], ['#vTR', ss.track_rear_mm]]) {
    const el = $(id, box);
    if (el !== document.activeElement) { el.value = mm || ''; el.removeAttribute('aria-invalid'); }
  }
}

function detail(ss) {
  if (!ss || !ss.vehicle) {
    return `<div class="panel"><h2 style="margin-top:0">${t('Автомобиль не выбран')}</h2>
      <p class="muted">${t('Найдите свою машину слева. Можно работать и без выбора — программа покажет углы, но не сравнит их с допуском.')}</p>
      <div class="actions"><button class="btn" id="vskip">${t('Продолжить без автомобиля')}</button></div></div>`;
  }
  const v = ss.vehicle;
  const lim = ss.limits;
  const title = v.source_kind === 'class_guidance' ? t('Ориентир по классу: {model}', { model: v.model }) : v.title;
  const fs = ss.front_suspension, rs = ss.rear_suspension;

  let trust = '';
  if (v.disclaimer) trust = `<div class="${v.source_kind === 'community' ? 'note' : 'warn'}" style="margin:10px 0">${esc(v.disclaimer)}</div>`;
  if (v.source_reference && v.source_kind !== 'class_guidance' && v.source_kind !== 'catalog') {
    trust += `<p class="muted" style="font-size:12.5px"><b>${t('Источник:')}</b> ${esc(v.source_reference)}${v.source_url ? ` <a href="${esc(v.source_url)}">${t('Открыть страницу источника')}</a>` : ''}</p>`;
  }
  if (lim && lim.id !== v.id) trust += `<div class="note" style="margin:10px 0">${t('Допуски для сравнения: {model} — ориентир по классу.', { model: `<b>${esc(lim.model)}</b>` })}</div>`;
  if (!lim) trust += `<div class="note" style="margin:10px 0">${t('Допусков для сравнения нет — углы будут показаны без оценки «в норме / не в норме».')}</div>`;

  return `
    <div class="panel vdetail">
      <h1>${esc(title)}</h1>
      <div style="display:flex;gap:6px;flex-wrap:wrap">${badgeFor(v)}</div>
      ${trust}
      ${v.notes ? `<p class="muted" style="font-size:13.5px">${esc(v.notes)}</p>` : ''}

      <h3>${t('Подвеска')}</h3>
      <div class="susp-pick">
        <label class="f">${t('Передняя')} ${suspSelect('vFront', 'front', fs.id)}
          <details class="help"><summary>${t('Как узнать, какая у меня?')}</summary><div>${esc(fs.identify)}</div></details>
        </label>
        <label class="f">${t('Задняя')} ${suspSelect('vRear', 'rear', rs.id)}
          <details class="help"><summary>${t('Как узнать?')}</summary><div>${esc(rs.identify)}</div></details>
        </label>
      </div>

      <h3>${t('Размеры')}</h3>
      <div class="cols3">
        <label class="f" data-rim-box="quiet">${t('Обод, дюймы')} ${rimInput('vRim')}
          <small data-rim-note></small></label>
        <label class="f">${t('Колея перед, мм')} <input type="text" inputmode="decimal" data-num id="vTF" placeholder="1400">
          <small>${t('Нужна для проверки струн.')}</small></label>
        <label class="f">${t('Колея зад, мм')} <input type="text" inputmode="decimal" data-num id="vTR" placeholder="1380"></label>
      </div>

      ${lim ? `<h3>${lim.id !== v.id ? t('Допуски (ориентир)') : t('Допуски')}</h3>${specTable(ss.spec)}` : ''}
      ${ss.conditions ? `<p class="muted" style="font-size:13px;margin-top:10px"><b>${t('Условия замера:')}</b> ${esc(ss.conditions)}</p>` : ''}

      <div class="actions">
        <button class="btn primary" id="vNext">${t('Далее: подготовка →')}</button>
        <button class="btn" id="vContrib">${v.local ? t('Изменить мои допуски') : t('Внести допуски из руководства')}</button>
        ${v.local ? `<button class="btn danger" id="vDel">${t('Удалить мои данные')}</button>` : ''}
      </div>
    </div>`;
}

function bindDetail(box) {
  const skip = $('#vskip', box);
  if (skip) { skip.onclick = () => go('prep'); return; }
  $('#vFront', box).onchange = e => updateSession({ front_suspension: e.target.value }).catch(err => toast(err.message, true));
  $('#vRear', box).onchange = e => updateSession({ rear_suspension: e.target.value }).catch(err => toast(err.message, true));
  bindRim(box);
  // Непонятное число не отправляем: поле и так красное, а прежняя колея ещё годится.
  const track = (id, key) => {
    const el = $(id, box);
    el.onchange = () => {
      const mm = parseNum(el.value) ?? 0;
      if (Number.isFinite(mm)) updateSession({ [key]: mm }).catch(err => toast(err.message, true));
    };
  };
  track('#vTF', 'track_front_mm');
  track('#vTR', 'track_rear_mm');
  $('#vNext', box).onclick = () => go('prep');
  $('#vContrib', box).onclick = () => go('contrib', { fromSession: true });
  const del = $('#vDel', box);
  if (del) del.onclick = async () => {
    if (!confirm(t('Удалить ваши допуски для этого автомобиля? Замеры останутся.'))) return;
    try {
      await api('/api/specs/' + encodeURIComponent(state.session.vehicle.id), { method: 'DELETE' });
      await updateSession({ spec_id: '' });
      search();
      toast(t('Удалено'));
    } catch (e) { toast(e.message, true); }
  };
}
