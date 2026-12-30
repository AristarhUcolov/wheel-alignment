// Экран «Регулировка»: живые показания, как на стенде.

import { state, on, emit, api, saveJob, toast, refreshSession, h, put, $, $$ } from '../state.js';
import { ValueBox, CarView, camberPicto, casterPicto, toePicto, glyphOf } from '../widgets.js';
import { WHEELS, wheelsOf, fmtParam, fmtRangeParam, fmtGap, specValue, shortLabel, paramKind, paramWheel, esc, statusText, fmtDM, fmtAge, srcName } from '../fmt.js';
import { t, lang } from '../i18n.js';
import { openDrawer, closeDrawer, go, drawerKey, snapshot, openPhone } from '../app.js';
import { prefs, setPref, setHelper } from '../prefs.js';
import { announce, wakeAudio, sounds, speak, stopSpeaking, speechAvailable } from '../assist.js';
import { figure } from '../illus.js';
import { rimMM, askRim, awaited } from '../rim.js';
import { setMethod } from './measure.js';

// Рисунок к углу в панели «что это».
const FIG = { camber: 'camber', toe: 'toe', caster: 'caster', sai: 'sai', thrust_angle: 'thrust',
  front_total_toe: 'toe', rear_total_toe: 'toe', front_cross_camber: 'camber', rear_cross_camber: 'camber', front_cross_caster: 'caster' };

let root, body, boxes = {}, car = null, pictos = {}, crossEls = {};

// Часть машины, о которой работа: колёса другой оси не ждут замера.
const scope = () => (state.session && state.session.scope) || '';
const inScope = front => !scope() || (scope() === 'front') === front;

const VIEWS = () => [
  { id: 'overview', name: t('Общий вид') },
  { id: 'front', name: t('Передняя ось') },
  { id: 'rear', name: t('Задняя ось') },
];

export function mount(el) {
  root = el;
  root.innerHTML = `
    <h1 class="sr-only">${t('Регулировка')}</h1>
    <div class="live-head">
      <div class="verdict" id="verdict"><span class="dot"></span><span class="txt" role="status" aria-live="polite">${t('Ждём показаний…')}</span><small id="verdictSub"></small></div>
      <div class="units" id="units" role="group" aria-label="${esc(t('Единицы'))}">
        <button data-u="dm" title="${esc(t('Градусы и минуты'))}" aria-label="${esc(t('Градусы и минуты'))}">° ′</button>
        <button data-u="deg" title="${esc(t('Десятичные градусы'))}" aria-label="${esc(t('Десятичные градусы'))}">0.00°</button>
        <button data-u="mm" title="${esc(t('Схождение в миллиметрах'))}" aria-label="${esc(t('Схождение в миллиметрах'))}">${t('мм')}</button>
      </div>
      <div class="assist" role="group" aria-label="${esc(t('Регулировка на слух'))}">
        <button class="icon-btn" id="aSound" title="${esc(t('Звуковые сигналы (F7)'))}" aria-label="${esc(t('Звуковые сигналы'))}">${ICON_SOUND}</button>
        <button class="icon-btn" id="aVoice" title="${esc(t('Озвучивать выбранный угол (F8)'))}" aria-label="${esc(t('Озвучивать выбранный угол'))}">${ICON_VOICE}</button>
      </div>
      <div class="units" id="views" role="group" aria-label="${esc(t('Вид'))}">${VIEWS().map(v => `<button data-v="${v.id}">${v.name}</button>`).join('')}</div>
    </div>
    <div class="next-step hidden" id="liveNext">
      <span class="ic" aria-hidden="true">➜</span>
      <span class="tx" role="status" aria-live="polite"></span>
      <button class="btn small" id="liveNextAlt"></button>
      <button class="btn small" id="liveNextBtn"></button>
    </div>
    <div class="live-body" id="liveBody"></div>`;
  body = $('#liveBody', root);

  $$('#units button', root).forEach(b => b.onclick = () => setUnits(b.dataset.u));
  $$('#views button', root).forEach(b => b.onclick = () => setView(b.dataset.v));
  $('#aSound', root).onclick = toggleSound;
  $('#aVoice', root).onclick = toggleVoice;

  $('#liveNextBtn', root).onclick = () => { if (next) next.run(); };
  $('#liveNextAlt', root).onclick = () => { if (next && next.alt) next.alt.run(); };
  on('frame', render);
  on('session', () => { build(); drawerBuiltFor = null; render(); });
  on('prefs', key => {
    state.units = prefs.units;
    if (key === 'liveView' || key === '*') { state.liveView = prefs.liveView; build(); }
    renderAssist();
    render();
  });
  build();
  renderAssist();
}

const ICON_SOUND = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 9h4l5-4v14l-5-4H4z" fill="currentColor"/><path d="M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>';
const ICON_VOICE = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="9" cy="8" r="4" fill="currentColor"/><path d="M2 21c0-4 3.5-6.5 7-6.5s7 2.5 7 6.5" fill="currentColor"/><path d="M17.5 5.5a4 4 0 0 1 0 5.5M20 3a7.5 7.5 0 0 1 0 10.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>';

function renderAssist() {
  if (!root) return;
  for (const [id, on] of [['#aSound', prefs.sound], ['#aVoice', prefs.voice]]) {
    const b = $(id, root);
    b.classList.toggle('on', !!on);
    b.setAttribute('aria-pressed', on ? 'true' : 'false');
  }
  $('#aVoice', root).hidden = !speechAvailable();
}

export function toggleSound() {
  const on = !prefs.sound;
  setPref('sound', on);
  if (on) { wakeAudio(); sounds.inside(); }
  toast(on ? t('Звуковые сигналы включены: выберите угол — чем ближе к допуску, тем чаще писк; вошли в допуск — перезвон.') : t('Звуковые сигналы выключены'));
  emit('fkeys');
}

export function toggleVoice() {
  const on = !prefs.voice;
  setPref('voice', on);
  if (on) speak(t('Голос включён. Выберите угол — я буду его читать.'));
  else stopSpeaking();
  toast(on ? t('Голос включён: выбранный угол читается вслух.') : t('Голос выключен'));
  emit('fkeys');
}

export function show() {
  if (car) car.revive();
  render();
}

// Миллиметры — только на известном ободе: пока его не вписали, на экране градусы.
const unitsNow = () => (state.units === 'mm' && !rimMM() ? 'dm' : state.units);

export function setUnits(u) {
  if (u === 'mm' && !rimMM()) { askRim(() => setUnits(u)); return; }
  state.units = u;
  setPref('units', u);
  render();
  emit('units', u);
}

export function setView(v) {
  state.liveView = v;
  setPref('liveView', v);
  emit('fkeys');
}

export function cycleView() {
  const views = VIEWS();
  const i = views.findIndex(v => v.id === state.liveView);
  setView(views[(i + 1) % views.length].id);
}

// Откуда открыли панель — туда вернуть фокус, когда её закроют.
let opener = null;

function pick(key) {
  opener = document.activeElement;
  state.selected = key;
  drawerBuiltFor = null;
  openParam(key);
  render();
  announce(key);
  const hd = $('#drawerBody h2');
  if (hd) hd.focus({ preventScroll: true });
}

// ── Построение вида ──────────────────────────────────────────────────

function build() {
  if (!body) return;
  boxes = {};
  pictos = {};
  crossEls = {};
  body.innerHTML = '';
  $$('#views button', root).forEach(b => b.classList.toggle('on', b.dataset.v === state.liveView));

  const mkBox = (key, opts) => {
    const b = new ValueBox(key, opts);
    b.el.onclick = () => pick(key);
    b.el.setAttribute('aria-haspopup', 'dialog');
    boxes[key] = b;
    return b.el;
  };
  const clickable = (el, key) => {
    el.onclick = () => pick(key);
    el.tabIndex = 0;
    el.setAttribute('role', 'button');
    el.addEventListener('keydown', e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); pick(key); } });
  };

  if (state.liveView === 'overview') {
    const ov = h(`<div class="ov"><div class="ov-side" id="ovL"></div><div class="ov-center" id="ovC"></div><div class="ov-side" id="ovR"></div></div>`);
    for (const w of WHEELS) {
      const card = h(`<div class="ov-wheel${inScope(w.front) ? '' : ' off'}"><h4><span>${w.name}</span><span class="src dim"></span></h4></div>`);
      card.dataset.wheel = w.key;
      if (w.front) card.append(mkBox('caster_' + w.key, { small: true }));
      card.append(mkBox('camber_' + w.key));
      card.append(mkBox('toe_' + w.key));
      $(w.left ? '#ovL' : '#ovR', ov).append(card);
    }
    car = new CarView({ onPick: pick });
    $('#ovC', ov).append(car.el);
    body.append(ov);
  } else {
    car = null;
    const front = state.liveView === 'front';
    const [L, R] = front ? ['FL', 'FR'] : ['RL', 'RR'];
    const ax = h(`<div class="axv${inScope(front) ? '' : ' off'}">
      <div class="axv-head"><div>${front ? t('Переднее левое') : t('Заднее левое')}</div><div>${front ? t('Передняя ось') : t('Задняя ось')}${inScope(front) ? '' : ` — ${t('не меряем')}`}</div><div>${front ? t('Переднее правое') : t('Заднее правое')}</div></div>
    </div>`);
    const cross = t('Δ лев − прав'), sum = t('Σ суммарное');
    const rows = front
      ? [['caster', t('Кастер'), casterPicto, 'front_cross_caster', cross],
         ['camber', t('Развал'), camberPicto, 'front_cross_camber', cross],
         ['toe', t('Схождение'), toePicto, 'front_total_toe', sum]]
      : [['camber', t('Развал'), camberPicto, 'rear_cross_camber', cross],
         ['toe', t('Схождение'), toePicto, 'rear_total_toe', sum]];
    for (const [kind, name, picto, crossKey, xl] of rows) {
      ax.append(mkBox(`${kind}_${L}`, { full: true, label: name }));
      const mid = h(`<div class="axv-mid"><div class="name">${name}</div><div class="pic"></div><div class="cross none">— — —</div><div class="xl">${xl}</div></div>`);
      const p = picto();
      mid.querySelector('.pic').append(p);
      pictos[kind] = p;
      crossEls[crossKey] = mid.querySelector('.cross');
      clickable(mid, crossKey);
      ax.append(mid);
      ax.append(mkBox(`${kind}_${R}`, { full: true, label: name }));
    }
    if (front) {
      const sai = t('Попер. наклон оси (SAI)');
      ax.append(mkBox('sai_FL', { small: true, label: sai }));
      ax.append(h(`<div class="axv-mid" style="cursor:default"><div class="xl">${t('SAI из замера с поворотом — только для сравнения бортов')}</div></div>`));
      ax.append(mkBox('sai_FR', { small: true, label: sai }));
    } else {
      ax.append(h('<div></div>'));
      const mid = h(`<div class="axv-mid"><div class="name">${t('Угол тяги')}</div><div class="cross none">— — —</div><div class="xl">${t('куда направлена задняя ось')}</div></div>`);
      crossEls.thrust_angle = mid.querySelector('.cross');
      clickable(mid, 'thrust_angle');
      ax.append(mid);
      ax.append(h('<div></div>'));
    }
    body.append(ax);
  }

  body.append(h(`<div class="live-empty hidden" id="liveEmpty">
    <div class="panel">
      <h2 style="margin-top:0">${t('Показаний пока нет')}</h2>
      <p class="muted">${t('Экран оживёт, как только придут данные: с телефона на колесе, с камеры, со своего датчика — или когда вы впишете то, что измерили руками, или числа с распечатки СТО.')}</p>
      <div class="actions" style="justify-content:center">
        <button class="btn primary" data-go="measure">${t('Выбрать способ замера')}</button>
        <button class="btn" data-phone>${t('Подключить телефон')}</button>
        <button class="btn" data-sim="start">${t('Запустить демонстрацию')}</button>
      </div>
    </div></div>`));
  $('[data-go]', body).onclick = () => go('measure');
  $('[data-phone]', body).onclick = () => openPhone();
  $('[data-sim]', body).onclick = () => api('/api/sim', { method: 'POST', body: { action: 'start' } })
    .then(() => refreshSession())
    .then(() => toast(t('Демонстрация: стрелками ← → можно «крутить» выбранный угол')))
    .catch(e => toast(e.message, true));
}

// ── Обновление ───────────────────────────────────────────────────────

// Рулеткой меряют сумму: у колеса схождения нет, но оно и не забыто.
function whyNone(key, P) {
  const w = paramWheel(key);
  if (w && !inScope(w.front)) return t('не меряем');
  const total = w && paramKind(key) === 'toe' && P[w.front ? 'front_total_toe' : 'rear_total_toe'];
  return total && total.has ? t('измерена сумма оси') : '';
}

function render() {
  if (!body) return;
  const f = state.frame;
  const ss = state.session;
  const rim = rimMM();
  $$('#units button', root).forEach(b => b.classList.toggle('on', b.dataset.u === unitsNow()));
  const P = f ? f.params : {};

  for (const [key, box] of Object.entries(boxes)) {
    box.update(P[key], state.units, rim, whyNone(key, P));
    box.el.classList.toggle('sel', state.selected === key);
  }
  if (car) car.update(f, state.units, rim);

  if (pictos.camber) pictos.camber.update(val(P, state.liveView === 'front' ? 'camber_FL' : 'camber_RL'), val(P, state.liveView === 'front' ? 'camber_FR' : 'camber_RR'));
  if (pictos.toe) pictos.toe.update(val(P, state.liveView === 'front' ? 'toe_FL' : 'toe_RL'), val(P, state.liveView === 'front' ? 'toe_FR' : 'toe_RR'));
  if (pictos.caster) pictos.caster.update(val(P, 'caster_FL'));
  for (const [key, el] of Object.entries(crossEls)) {
    const p = P[key];
    const g = glyphOf(p);
    const text = fmtParam(key, p, state.units);
    el.textContent = g ? `${g} ${text}` : text;
    el.className = 'cross ' + (!p || !p.has ? 'none' : p.status === 'no_spec' ? '' : p.status);
    const mid = el.closest('.axv-mid');
    const aria = `${shortLabel(key)}: ${p && p.has ? text + (p.spec ? ', ' + statusText(p.status) : '') : t('нет показаний')}`;
    if (mid && mid.getAttribute('aria-label') !== aria) mid.setAttribute('aria-label', aria);
  }

  // Источник данных по колёсам в общем виде.
  $$('.ov-wheel', body).forEach(card => {
    const w = card.dataset.wheel;
    const p = P['camber_' + w] || {};
    const tt = P['toe_' + w] || {};
    const ps = [p, tt, P['caster_' + w] || {}].filter(x => x.has && x.src);
    // Записанное показание — не текущее: колесо могли с тех пор крутить.
    const held = Math.max(...ps.filter(x => x.held).map(x => x.age_s || 0), -1);
    const text = card.classList.contains('off') ? t('не меряем')
      : [[...new Set(ps.map(x => (x.rough ? '≈ ' + srcName(x.src) : srcName(x.src))))].join(', '), held >= 0 && fmtAge(held)].filter(Boolean).join(' · ');
    const el = card.querySelector('.src');
    if (el.textContent !== text) {
      el.textContent = text;
      el.title = held >= 0 ? t('записано {age}', { age: fmtAge(held) }) : '';
    }
  });

  // Итог.
  const v = $('#verdict', root);
  const sub = $('#verdictSub', root);
  let cls = '', txt = t('Ждём показаний…'), subtxt = '';
  if (f && f.measured > 0) {
    if (!f.has_limits) { txt = t('Допуски не заданы — показаны только измеренные углы'); }
    else if (f.overall === 'good') { cls = 'good'; txt = t('Все измеренные углы в допуске'); }
    else if (f.overall === 'marginal') { cls = 'marginal'; txt = t('В допуске, но у границы'); }
    else if (f.overall === 'bad') { cls = 'bad'; txt = t('Вне допуска: {n}', { n: f.out_of_spec }); }
    else { txt = t('Для измеренных углов допусков нет'); }
    subtxt = f.all_stable ? t('показания стабильны') : t('показания меняются…');
    if (anyRough(P)) subtxt += ' · ' + t('≈ — измерено грубо');
    if (!f.thrust_referenced && (P.toe_FL?.has || P.toe_FR?.has)) {
      subtxt += ' · ' + (P.rear_total_toe?.has ? t('схождение от оси машины (сзади — только сумма)')
        : t('схождение от оси машины (задняя ось не измерена)'));
    }
  }
  if (f && !state.connected) { cls = ''; txt = t('Нет связи с программой — переподключаюсь…'); }
  v.className = 'verdict ' + cls;
  // Текст меняется, только когда меняется смысл: иначе экранный диктор
  // повторял бы его десять раз в секунду.
  const tx = v.querySelector('.txt');
  if (tx.textContent !== txt) tx.textContent = txt;
  if (sub.textContent !== subtxt) sub.textContent = sub.title = subtxt;

  const empty = $('#liveEmpty', body);
  if (empty) empty.classList.toggle('hidden', !!(f && f.measured > 0));

  renderNext();
  if (drawerKey() && state.selected) openParam(state.selected, true);
}

// ── Что делать дальше ────────────────────────────────────────────────
// Одна строка над табло ведёт по работе целиком: снимок «до», затем углы в
// правильном порядке — задняя ось (она задаёт линию тяги), кастер, развал и
// в самом конце схождение, — снимок «после» и протокол. Новичку не нужно
// помнить порядок, мастеру строка не мешает.

const ORDER = ['camber_RL', 'camber_RR', 'rear_cross_camber', 'toe_RL', 'toe_RR', 'rear_total_toe', 'thrust_angle',
  'caster_FL', 'caster_FR', 'front_cross_caster', 'camber_FL', 'camber_FR', 'front_cross_camber',
  'toe_FL', 'toe_FR', 'front_total_toe'];

function adjustableHere(key) {
  const ss = state.session;
  const info = ss && ss.params ? ss.params[key] : null;
  if (!['camber', 'toe', 'caster', 'thrust_angle'].includes(paramKind(key))) return true;
  const adv = suspAdvice(key);
  return !(info && !info.adjustable && adv && adv.adj && !adv.adj.usual);
}

// Чего не хватает до полного замера. Сумма схождения с рулетки или с листа СТО
// — тоже схождение: по колёсам его там нет, и спрашивать не о чем.
function missing(P) {
  const has = k => P[k] && P[k].has;
  const ws = wheelsOf(scope());
  const parts = [];
  for (const [name, miss] of [
    [t('развал'), ws.filter(w => !has('camber_' + w.key))],
    [t('схождение'), ws.filter(w => !has('toe_' + w.key) && !has(w.front ? 'front_total_toe' : 'rear_total_toe'))],
  ]) {
    if (!miss.length) continue;
    parts.push(miss.length === ws.length ? t('{what} всех колёс', { what: name }) : `${name} (${miss.map(w => w.name.toLowerCase()).join(', ')})`);
  }
  return parts.join('; ');
}

const note = k => ((state.session && state.session.notes) || {})[k];

// Человек решил сам, и больше об этом не спрашиваем: enough — одного развала
// или одной оси достаточно, rough — грубого замера телефоном тоже.
function decided(key) {
  saveJob({ notes: { ...((state.session && state.session.notes) || {}), [key]: '1' } });
  render();
}

// Есть ли на экране показания телефона, чей браузер округляет датчик.
const anyRough = P => Object.values(P).some(p => p.has && p.rough);

function nextStep() {
  const f = state.frame, ss = state.session || {};
  if (!f || !state.connected) return null;
  // Числа ввели, а на экране пусто: сказать, чего им не хватает.
  const wait = ss.sim_running ? '' : awaited();
  if (wait === 'rim') {
    return { text: t('Вы ввели миллиметры, но размер обода не указан — в градусы их не перевести.'), btn: t('Вписать обод'), run: () => askRim() };
  }
  if (wait === 'tyre') {
    return { text: t('Вы измерили схождение рулеткой, но размер шины не указан — в градусы его не перевести.'),
      btn: t('К замеру'), run: () => { setMethod('manual'); go('measure'); } };
  }
  if (!f.measured) return null;
  const P = f.params;
  if (!f.has_limits) {
    return { text: t('Допуски не заданы — выберите автомобиль или ориентир по классу, и программа покажет, что в норме, а что нет.'),
      btn: t('Выбрать автомобиль'), run: () => go('vehicle') };
  }
  const list = note('enough') ? '' : missing(P);
  if (!ss.has_before) {
    if (list) {
      return { text: t('Ещё не измерено — {list}. Сначала измерьте всё, что собирались, и только потом крутите.', { list }),
        btn: t('К замеру'), run: () => go('measure'), alt: { btn: t('Больше не мерю'), run: () => decided('enough') } };
    }
    if (anyRough(P) && !note('rough')) {
      return { text: t('Всё измерено, но телефоном — грубо: его браузер округляет датчик наклона, развал может ошибаться на 0,5°, кастер — на 1°. Точно меряет та же страница, открытая в Firefox.'),
        btn: t('Как открыть'), run: () => openPhone(), alt: { btn: t('Оставить так'), run: () => decided('rough') } };
    }
    return { text: t('Всё измерено. Прежде чем крутить, сделайте снимок «до» — с ним в отчёте будет видно, что изменилось.'),
      btn: t('Снимок «до» (F5)'), run: () => snapshot('before') };
  }
  const bad = ORDER.filter(k => P[k] && P[k].has && P[k].status === 'bad');
  if (bad.length) {
    const key = bad.find(adjustableHere) || bad[0];
    const p = P[key];
    const info = ss.params && ss.params[key];
    const what = info ? info.label : shortLabel(key);
    const gap = fmtGap(key, -p.deviation, state.units, rimMM());
    const text = adjustableHere(key)
      ? t('Сейчас регулируйте: {what} — до допуска {v}.', { what, v: gap })
      : t('{what} вне допуска на {v} и штатно не регулируется — ищите износ или деформацию.', { what, v: gap });
    return { cls: 'bad', text: bad.length > 1 ? `${text} ${t('Всего вне допуска: {n}.', { n: bad.length })}` : text,
      btn: t('Как регулировать'), run: () => pick(key) };
  }
  if (!ss.has_after) {
    const after = { btn: t('Снимок «после» (F5)'), run: () => snapshot('after') };
    if (list) {
      return { text: t('Измеренное — в допуске. Ещё не измерено: {list}.', { list }), btn: t('К замеру'), run: () => go('measure'), alt: after };
    }
    if (f.overall !== 'good' && f.overall !== 'marginal') {
      return { text: t('Для измеренных углов допусков нет — сверьте их с руководством. Закончили — сделайте снимок «после».'), ...after,
        alt: { btn: t('Отчёт (F6)'), run: () => go('report') } };
    }
    return { cls: 'good', text: f.overall === 'marginal'
      ? t('Все углы в допуске, некоторые — у границы: их можно подвести ближе к номиналу. Или сделайте снимок «после».')
      : t('Все углы в допуске. Крутили регулировку — сделайте снимок «после»; не крутили — отчёт уже готов.'),
      ...after, alt: { btn: t('Отчёт (F6)'), run: () => go('report') } };
  }
  return { cls: 'good', text: t('Готово: снимки «до» и «после» сделаны, отчёт можно печатать.'), btn: t('Отчёт (F6)'), run: () => go('report') };
}

let next = null, nextShown = '';
function renderNext() {
  const el = $('#liveNext', root);
  if (!el) return;
  next = nextStep();
  const sig = next ? [next.cls, next.text, next.btn, next.alt && next.alt.btn].join('|') : '';
  if (sig === nextShown) return;
  nextShown = sig;
  el.classList.toggle('hidden', !next);
  if (!next) return;
  el.className = 'next-step' + (next.cls ? ' ' + next.cls : '');
  $('.tx', el).textContent = next.text;
  $('#liveNextBtn', root).textContent = next.btn;
  const alt = $('#liveNextAlt', root);
  alt.classList.toggle('hidden', !next.alt);
  alt.textContent = next.alt ? next.alt.btn : '';
}

const val = (P, k) => (P[k] && P[k].has ? P[k].v : 0);

// ── Боковая панель: как регулировать выбранный угол ─────────────────

const EXPLAIN = {
  camber: () => t('Развал — наклон колеса поперёк машины. «Плюс» — верх колеса наружу. Разный развал слева и справа тянет машину в сторону большего плюса; большой минус съедает внутренний край шины, большой плюс — наружный.'),
  toe: () => t('Схождение — поворот колеса в плане. «Плюс» — передний край колеса повёрнут к центру машины. Главный угол для износа шин: лишние десять минут стирают протектор «пилой» за сезон.'),
  caster: () => t('Кастер (продольный наклон оси поворота, у шкворневых машин — шкворня). «Плюс» — верх оси назад. Он возвращает руль в прямое положение; разница слева и справа тянет машину в сторону меньшего кастера.'),
  sai: () => t('Поперечный наклон оси поворота. Задан конструкцией и не регулируется. Из замера с поворотом он получается неточным — пользуйтесь им только для сравнения бортов: большая разница означает погнутую деталь.'),
  front_total_toe: () => t('Сумма схождения обоих передних колёс. Её легко получить неправильно распределённой — и тогда руль стоит криво. Поэтому выставляйте схождение каждого колеса, а не только сумму.'),
  rear_total_toe: () => t('Сумма схождения задних колёс. У неразрезного моста и балки не регулируется — отклонение говорит о деформации.'),
  front_cross_camber: () => t('Разница развала левого и правого колеса. Именно она, а не сами значения, чаще всего уводит машину в сторону.'),
  rear_cross_camber: () => t('Разница развала задних колёс. У моста и балки — признак деформации.'),
  front_cross_caster: () => t('Разница кастера левого и правого колеса. Машину тянет в сторону колеса с меньшим кастером.'),
  thrust_angle: () => t('Угол тяги — куда направлена задняя ось относительно оси симметрии машины. Если он не ноль, машина едет чуть боком, а руль при езде прямо стоит криво. Переднее схождение программа отсчитывает от линии тяги, чтобы руль встал ровно.'),
};

function suspAdvice(key) {
  const ss = state.session;
  if (!ss) return null;
  const kind = paramKind(key);
  const w = paramWheel(key);
  const front = w ? w.front : key.startsWith('front');
  const susp = front ? ss.front_suspension : ss.rear_suspension;
  if (key === 'thrust_angle') return { susp: ss.rear_suspension, adj: ss.rear_suspension.toe };
  const field = kind.includes('camber') ? 'camber' : kind.includes('caster') ? 'caster' : kind.includes('toe') ? 'toe' : null;
  if (!field) return { susp, adj: null };
  return { susp, adj: susp[field] };
}

// Помощник регулировки: сколько градусов даёт один шаг регулятора на этой
// машине, узнаётся из первого же шага — дальше программа считает, сколько
// ещё крутить и в какую сторону. Схема из руководства не нужна. Узнанное
// хранится в настройках программы — пригодится и на следующей такой машине.
const helperKey = key => ((state.session && state.session.vehicle && state.session.vehicle.id) || '-') + '|' + key;

function quarters(n) {
  const q = Math.round(Math.abs(n) * 4);
  const whole = Math.floor(q / 4), frac = ['', '¼', '½', '¾'][q % 4];
  return (whole ? String(whole) : '') + frac || '0';
}

// «¼ оборота», «1 оборот», «2 оборота», «5 оборотов» — по-русски; по-английски
// «turn(s)».
function stepWord(key, n = 0.5) {
  const toe = paramKind(key) === 'toe';
  const forms = toe
    ? [t('оборот тяги'), t('оборота тяги'), t('оборотов тяги')]
    : [t('шаг регулятора'), t('шага регулятора'), t('шагов регулятора')];
  const q = Math.round(Math.abs(n) * 4) / 4;
  if (lang === 'en') return q === 1 ? forms[0] : forms[1];
  if (q % 1) return forms[1];
  const k = q % 100, d = q % 10;
  if (k >= 11 && k <= 14) return forms[2];
  if (d === 1) return forms[0];
  if (d >= 2 && d <= 4) return forms[1];
  return forms[2];
}

let drawerBuiltFor = null;

// openParam строит панель один раз; дальше updateParam меняет только цифры —
// иначе перестройка 12 раз в секунду съедала бы нажатия на кнопки.
export function openParam(key, refresh = false) {
  if (refresh && drawerBuiltFor === key) { updateParam(key); return; }
  const ss = state.session;
  const info = ss && ss.params ? ss.params[key] : null;
  const kind = paramKind(key);
  const perWheel = !!paramWheel(key);

  const simAdjustable = ss && ss.sim_running && ['camber', 'toe', 'caster'].includes(kind) && perWheel;
  const adv = suspAdvice(key);
  const method = info && info.method;
  let adjust = '';
  if (method) adjust += `<p><b>${t('Для этой модели:')}</b> ${esc(method)}</p>`;
  if (adv && adv.adj && adv.adj.how) {
    adjust += `<p><b>${esc(adv.susp.name)}:</b> ${esc(adv.adj.how)}</p>`;
    if (adv.adj.tip) adjust += `<p class="note">${esc(adv.adj.tip)}</p>`;
  }
  const notAdjustable = info && !info.adjustable && ['camber', 'toe', 'caster', 'thrust_angle'].includes(kind) && (adv && adv.adj && !adv.adj.usual);
  const canHelp = perWheel && ['camber', 'toe', 'caster'].includes(kind);
  const explain = EXPLAIN[kind];

  const html = `
    <h2 tabindex="-1" id="dTitle">${esc(info ? info.label : shortLabel(key))}</h2>
    <div class="muted" id="dStatus"></div>
    <div class="big" id="dBig"></div>
    <div class="target" id="dTarget"></div>
    <div class="togo" id="dTogo"></div>
    <div class="warn hidden" id="dRough"><b>${t('≈ Показание грубое.')}</b> ${t('Браузер телефона округляет датчик наклона, поэтому развал может ошибаться на 0,5°, а кастер — на 1°. Точно меряет та же страница, открытая в Firefox (Android) или Safari (iPhone).')}</div>
    ${simAdjustable ? `
      <div class="sect"><h3>${t('Демонстрация: крутим регулировку')}</h3>
        <div class="adj-btns">
          <button class="btn" data-repeat data-adj="-0.25">−0°15′</button><button class="btn" data-repeat data-adj="-0.05">−0°03′</button>
          <button class="btn" data-repeat data-adj="0.05">+0°03′</button><button class="btn" data-repeat data-adj="0.25">+0°15′</button>
        </div>
        <p class="muted" style="text-align:center;font-size:12.5px">${t('Или стрелками ← → на клавиатуре (с Shift — крупнее). Обратите внимание: кастер и развал тянут за собой схождение.')}</p>
      </div>` : ''}
    ${canHelp ? `
      <div class="sect"><h3>${t('Помощник: сколько крутить')}</h3>
        <p class="muted" style="font-size:13px">${t('Нажмите «Запомнить», поверните регулятор на известную величину, дождитесь «стабильно» и нажмите, на сколько повернули. Программа узнает, сколько даёт шаг на вашей машине, и дальше будет подсказывать, сколько ещё крутить.')}</p>
        <div id="dHelp"></div>
        <div class="adj-btns" style="flex-wrap:wrap">
          <button class="btn small" data-h="mark">${t('Запомнить положение')}</button>
          <button class="btn small" data-h="0.25">¼</button><button class="btn small" data-h="0.5">½</button>
          <button class="btn small" data-h="1">1</button><button class="btn small" data-h="2">2</button>
          <button class="btn small danger" data-h="forget">${t('Забыть')}</button>
        </div>
        <p class="dim" style="text-align:center;font-size:12px">${paramKind(key) === 'toe' ? t('¼, ½, 1, 2 — на сколько оборотов тяги вы повернули') : t('¼, ½, 1, 2 — на сколько шагов регулятора вы повернули')}</p>
      </div>` : ''}
    <div class="sect hidden" id="dCenter"></div>
    <div class="sect hidden" id="dNotes"></div>
    ${explain ? `<div class="sect"><h3>${t('Что это')}</h3><p>${esc(explain())}</p>${FIG[kind] ? figure(FIG[kind], { caption: false }) : ''}</div>` : ''}
    ${adjust ? `<div class="sect"><h3>${t('Чем регулируется')}</h3>${adjust}${kind.includes('toe') || kind === 'thrust_angle' ? figure('tieRod') : ''}</div>` : ''}
    ${notAdjustable ? `<div class="warn">${t('На этой конструкции угол штатно не регулируется. Если он вне допуска — ищите износ или деформацию, а не регулировочный болт.')}</div>` : ''}
    <p class="dim" id="dSrc" style="margin-top:14px;font-size:12px"></p>`;

  openDrawer(html, key, refresh);
  drawerBuiltFor = key;
  const b = $('#drawerBody');
  $$('[data-adj]', b).forEach(x => x.onclick = () => simAdjust(key, parseFloat(x.dataset.adj)));
  $$('[data-h]', b).forEach(x => x.onclick = () => helperAction(key, x.dataset.h));
  updateParam(key);
}

function helperAction(key, what) {
  const p = state.frame && state.frame.params[key];
  const hk = helperKey(key);
  const hs = { ...(prefs.helper[hk] || {}) };
  if (what === 'forget') { setHelper(hk, null); updateParam(key); return; }
  if (!p || !p.has) { toast(t('Нет показаний по этому углу'), true); return; }
  if (what === 'mark') {
    hs.base = p.v;
    setHelper(hk, hs);
    toast(t('Запомнено. Поверните регулятор и нажмите, на сколько.'));
  } else {
    if (hs.base === undefined) { toast(t('Сначала нажмите «Запомнить положение», потом поворачивайте'), true); return; }
    if (!p.stable) { toast(t('Дождитесь, пока показания успокоятся'), true); return; }
    const turns = parseFloat(what);
    const delta = p.v - hs.base;
    if (Math.abs(delta) < 0.005) { toast(t('Угол почти не изменился — поверните сильнее или проверьте, тот ли регулятор'), true); return; }
    hs.rate = delta / turns;
    hs.base = p.v;
    setHelper(hk, hs);
    toast(paramKind(key) === 'toe'
      ? t('Один оборот даёт {v}', { v: fmtDM(Math.abs(hs.rate), { sign: false }) })
      : t('Один шаг даёт {v}', { v: fmtDM(Math.abs(hs.rate), { sign: false }) }));
  }
  updateParam(key);
}

function updateParam(key) {
  const b = $('#drawerBody');
  if (!b || drawerBuiltFor !== key) return;
  const f = state.frame;
  const ss = state.session;
  const p = f && f.params[key];
  const units = state.units;
  const rim = rimMM();
  const fmt = d => specValue(key, d, units, rim);
  const status = !p || !p.has ? 'none' : p.status;
  const set = (id, v) => { const el = $(id, b); if (el) el.innerHTML = v; };

  set('#dStatus', p && p.has ? esc(statusText(p.status)) + ' · ' + (p.stable ? t('показания стабильны') : t('показания меняются')) : t('нет показаний'));
  const big = $('#dBig', b);
  big.className = 'big ' + status;
  const g = glyphOf(p);
  big.textContent = (g ? g + ' ' : '') + fmtParam(key, p, units);
  const target = $('#dTarget', b);
  target.className = 'target' + (p && p.spec ? '' : ' muted');
  target.textContent = p && p.spec ? t('норма {range} · номинал {nom}', { range: fmtRangeParam(key, p.spec, units, rim), nom: fmt(p.spec.nominal) }) : t('допуск не задан');

  const togo = $('#dTogo', b);
  if (p && p.has && p.spec) {
    const d = p.to_nominal;
    const arrow = Math.abs(d) < 1e-4 ? '' : d > 0
      ? '<svg viewBox="0 0 24 24"><path d="M12 3 L21 14 H15 V21 H9 V14 H3 Z" fill="currentColor"/></svg>'
      : '<svg viewBox="0 0 24 24"><path d="M12 21 L21 10 H15 V3 H9 V10 H3 Z" fill="currentColor"/></svg>';
    togo.style.display = '';
    togo.style.color = p.status === 'bad' ? 'var(--red)' : 'var(--green)';
    togo.innerHTML = `${arrow}<span>${t('до номинала {v}', { v: fmt(d) })}</span>`;
  } else togo.style.display = 'none';

  $('#dRough', b).classList.toggle('hidden', !(p && p.has && p.rough));
  const help = $('#dHelp', b);
  if (help) {
    const hs = prefs.helper[helperKey(key)] || {};
    let txt = '';
    if (hs.base !== undefined && p && p.has) {
      txt += `<p class="num" style="text-align:center">${t('запомнено {base} · сейчас {now} · сдвиг {d}', { base: fmtDM(hs.base), now: fmtDM(p.v), d: fmtDM(p.v - hs.base) })}</p>`;
    }
    if (hs.rate && p && p.has && p.spec) {
      const n = p.to_nominal / hs.rate;
      const one = paramKind(key) === 'toe'
        ? t('Один оборот тяги ≈ {v}.', { v: fmtDM(Math.abs(hs.rate), { sign: false }) })
        : t('Один шаг ≈ {v}.', { v: fmtDM(Math.abs(hs.rate), { sign: false }) });
      const rest = Math.abs(n) < 0.125
        ? `<b>${t('Вы на номинале — дальше не крутите.')}</b>`
        : `<b>${t('До номинала ≈ {n} {word}', { n: quarters(n), word: stepWord(key, n) })}</b> — ${n > 0 ? t('в ту же сторону, что и прошлый поворот') : t('в сторону, обратную прошлому повороту')}.`;
      txt += `<div class="ok-box" style="margin:6px 0">${one}<br>${rest}</div>`;
    }
    help.innerHTML = txt;
  }
  set('#dSrc', p && p.src ? t('Источник: {s}', { s: esc(srcName(p.src)) }) + (p.held ? ` · ${t('записано {age}', { age: fmtAge(p.age_s || 0) })}` : '') : '');
  drawerExtras(key);
}

// Дополнения к панели угла, которые зависят от соседних показаний.
function drawerExtras(key) {
  const b = $('#drawerBody');
  const f = state.frame;
  if (!b || !f) return;
  const P = f.params;
  const kind = paramKind(key);
  const has = k => P[k] && P[k].has;

  // Руль: схождение колёс разное — при езде прямо руль будет повёрнут. Левое
  // колесо со схождением «+» смотрит вправо, правое — влево; их средний
  // поворот (Л − П) / 2 — и есть куда «рулят» колёса при прямом руле.
  const center = $('#dCenter', b);
  let ch = '';
  if ((key === 'toe_FL' || key === 'toe_FR' || key === 'front_total_toe') && has('toe_FL') && has('toe_FR')) {
    const steer = (P.toe_FL.v - P.toe_FR.v) / 2;
    const split = fmtDM(Math.abs(P.toe_FL.v - P.toe_FR.v), { sign: false });
    ch = Math.abs(steer) < 0.05
      ? `<div class="ok-box">✓ ${t('Схождение поровну между колёсами — при езде прямо руль будет стоять ровно (если при замере он был зафиксирован прямо).')}</div>`
      : `<div class="warn">${steer > 0
        ? t('Схождение колёс разное (разница {d}): при езде прямо руль будет повёрнут ВЛЕВО.', { d: split })
        : t('Схождение колёс разное (разница {d}): при езде прямо руль будет повёрнут ВПРАВО.', { d: split })}
        ${t('Выставьте руль прямо, зафиксируйте и доведите каждое колесо до его номинала — тогда обе половины схождения равны и руль встанет ровно.')}</div>`;
  } else if (key === 'front_total_toe' && has(key)) {
    ch = `<div class="note">${t('Измерена только сумма. Ровно ли стоит руль, покажет поездка: на прямой он повёрнут влево — убавьте схождение левому колесу и на столько же прибавьте правому, вправо — наоборот. Сумма не изменится.')}</div>`;
  }
  // SAI: разница слева и справа больше 1° — погнутая деталь (бюллетень
  // Hyundai 20-SS-001H). Из замера с поворотом SAI неточен — честно об этом.
  if (kind === 'sai' && has('sai_FL') && has('sai_FR')) {
    const d = P.sai_FL.v - P.sai_FR.v;
    const fromSweep = [P.sai_FL.src, P.sai_FR.src].some(src => src !== 'optical' && src !== 'camera-live');
    if (Math.abs(d) > 1) {
      const low = d < 0 ? t('левом') : t('правом');
      ch += `<div class="warn">${t('SAI слева и справа различается на {d}. Меньше на {side} колесе — по бюллетеню Hyundai 20-SS-001H это бывает при погнутом нижнем рычаге; больше на другом — при повреждённой верхней опоре стойки.', { d: fmtDM(Math.abs(d), { sign: false }), side: low })}
        ${fromSweep ? t('Но SAI из замера с поворотом неточен: ошибка нуля угломера 0,1° даёт почти 2° SAI. Прежде чем менять детали, подтвердите камерой.') : ''}</div>`;
    } else {
      ch += `<div class="ok-box">✓ ${t('SAI слева и справа различается меньше чем на 1° — по этому признаку детали не погнуты.')}</div>`;
    }
  }
  put(center, ch);
  center.classList.toggle('hidden', !ch);

  // Замечания замера кастера — что заметил расчёт (биение, мало поворота,
  // поворот не в ту сторону).
  const notes = $('#dNotes', b);
  const ws = (kind === 'caster' || kind === 'sai' || kind === 'front_cross_caster') ? (f.warnings || []) : [];
  const nh = ws.length ? `<h3>${t('Замечания к замеру')}</h3><ul class="plain warn" style="padding-left:28px">${[...new Set(ws)].map(w => `<li>${esc(w)}</li>`).join('')}</ul>` : '';
  put(notes, nh);
  notes.classList.toggle('hidden', !nh);
}

export function simAdjust(key, delta) {
  return api('/api/sim', { method: 'POST', body: { action: 'adjust', key, delta } })
    .catch(e => toast(e.message, true));
}

export function selectedKey() { return state.selected; }

export function closeParam() {
  const wasOpen = !!state.selected;
  state.selected = null;
  drawerBuiltFor = null;
  closeDrawer();
  render();
  stopSpeaking();
  if (wasOpen && opener && document.body.contains(opener)) opener.focus({ preventScroll: true });
  opener = null;
}
