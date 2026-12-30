// Общее состояние интерфейса и связь с программой.

import { t } from './i18n.js';

const listeners = new Map();

export const state = {
  session: null,     // /api/session — машина на стенде и всё, что для неё введено
  frame: null,       // последний кадр живых показаний
  screen: 'vehicle',
  units: 'dm',       // 'dm' — градусы и минуты, 'deg' — градусы, 'mm' — схождение в мм
  liveView: 'overview',
  selected: null,    // ключ параметра, открытого в боковой панели
  connected: false,
};

export function on(event, fn) {
  if (!listeners.has(event)) listeners.set(event, new Set());
  listeners.get(event).add(fn);
  return () => listeners.get(event).delete(fn);
}
export function emit(event, data) {
  for (const fn of listeners.get(event) || []) {
    try { fn(data); } catch (e) { console.error(event, e); }
  }
}

// Двойной щелчок по кнопке — то же, что одинарный. Иначе второй пришёлся бы на
// то, чего человек ещё не видел (шаг проскочил, окно закрылось сразу после
// открытия), или отменил бы сделанное первым: снял отметку, выключил звук.
// Кнопки «±», по которым щёлкают подряд, помечены data-repeat.
const ONCE = 'button, a, summary, [role=button], [type=checkbox], [type=radio]';
const once = at => {
  const label = at.closest('label'), box = label && label.control;
  return !at.closest('[data-repeat]') && !!(at.closest(ONCE) || (box && box.matches(ONCE)) || at.matches('.modal-back'));
};
const ignore = e => { e.preventDefault(); e.stopPropagation(); };
for (const type of ['mousedown', 'click']) document.addEventListener(type, e => { if (e.detail > 1 && once(e.target)) ignore(e); }, true);
// Enter держат — нажали всё равно один раз.
document.addEventListener('keydown', e => { if (e.repeat && e.key === 'Enter' && once(e.target)) ignore(e); }, true);

// Части работы, которые читает только интерфейс: отметки подготовки, струны,
// шапка протокола. Хранит их программа — в файле работы, а не в браузере:
// закрыли программу, открыли завтра — всё на месте. Запись отложенная и
// по частям: печатать в поле можно сколько угодно быстро.
const jobPending = {}; // набрано, ещё не ушло
const jobSent = {}; // ушло, но программа ещё не ответила
let jobTimer = null;
export function saveJob(patch) {
  Object.assign(jobPending, patch);
  overlay(patch);
  clearTimeout(jobTimer);
  jobTimer = setTimeout(flushJob, 400);
}

function overlay(patch) {
  const ss = state.session;
  if (!ss) return;
  if (patch.checks) ss.checks = patch.checks;
  if (patch.box) ss.box = patch.box;
  if (patch.report) ss.report_meta = patch.report;
  if (patch.notes) ss.notes = patch.notes;
}

// Свежая работа от программы. То, что человек набрал за эти доли секунды и что
// до программы ещё не дошло, остаётся поверх неё: иначе следующая буква
// сохранила бы старое.
function accept(session) {
  state.session = session;
  overlay(jobSent);
  overlay(jobPending);
  emit('session', state.session);
  return state.session;
}

// Формы, которые отправляют набранное с задержкой, регистрируют здесь, как
// дослать его сразу: снимок и смена машины не должны опередить последнюю цифру.
const flushers = new Set();
export function onFlush(fn) { flushers.add(fn); }

export async function flushJob() {
  await Promise.all([...flushers].map(fn => fn()));
  clearTimeout(jobTimer);
  const body = { ...jobPending };
  for (const k of Object.keys(jobPending)) delete jobPending[k];
  if (!Object.keys(body).length) return;
  Object.assign(jobSent, body);
  try { await api('/api/job', { method: 'POST', body }); } catch (e) { toast(e.message, true); }
  for (const k of Object.keys(body)) if (jobSent[k] === body[k]) delete jobSent[k];
}
// Перед закрытием окна — дописать то, что ещё не ушло.
window.addEventListener('beforeunload', () => {
  if (!Object.keys(jobPending).length) return;
  try {
    navigator.sendBeacon && navigator.sendBeacon('/api/job', new Blob([JSON.stringify(jobPending)], { type: 'application/json' }));
  } catch { /* не успели — не страшно */ }
});

// Другая работа на экране: новая машина или запись из журнала. Прежняя
// уходит в журнал со всем, что для неё введено и измерено. Калибровки
// телефонов и камер остаются — они принадлежат оборудованию.
function adopt(session) {
  for (const typed of [jobPending, jobSent]) for (const k of Object.keys(typed)) delete typed[k];
  clearTimeout(jobTimer);
  state.session = session;
  state.selected = null;
  emit('job');
  emit('session', session);
  return session;
}

export async function newJob() {
  await flushJob();
  return adopt(await api('/api/job/new', { method: 'POST', body: {} }));
}

// again — та же машина, новый замер.
export async function openJob(id, again = false) {
  await flushJob();
  return adopt(await api('/api/jobs/open', { method: 'POST', body: { id, again } }));
}

// ── HTTP ─────────────────────────────────────────────────────────────

export async function api(path, { method = 'GET', body, form } = {}) {
  const opt = { method, headers: {} };
  if (form) {
    opt.body = form;
  } else if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  let r;
  try {
    r = await fetch(path, opt);
  } catch (e) {
    throw new Error(t('Нет связи с программой: {msg}', { msg: e.message }));
  }
  let data = null;
  const text = await r.text();
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!r.ok) {
    const err = new Error((data && data.error) || t('Ошибка {code}', { code: r.status }));
    err.data = data;
    err.status = r.status;
    throw err;
  }
  return data;
}

export async function refreshSession() {
  return accept(await api('/api/session'));
}

export async function updateSession(patch) {
  return accept(await api('/api/session', { method: 'POST', body: patch }));
}

// ── Поток живых кадров ───────────────────────────────────────────────

// Поток держит соединение всё время, а браузер даёт не больше шести на один
// адрес — на все вкладки вместе. Поэтому страница, на которую не смотрят,
// поток отпускает: иначе, накопив вкладок, следующую было бы не открыть.
// Звук и голос слушают как раз не глядя — с ними поток идёт и в фоне.
let es = null, streaming = false, letGoTimer;
let left = ''; // работа, какой её оставили, уходя со страницы
const listening = [];
export function keepStreamWhile(fn) { listening.push(fn); }

function letGo() {
  if (es) es.close();
  es = null;
}

function outOfSight() {
  clearTimeout(letGoTimer);
  letGoTimer = setTimeout(async () => {
    if (listening.some(fn => fn())) return;
    letGo();
    try {
      const s = JSON.stringify(await api('/api/session'));
      if (!es) left = s;
    } catch { /* сверять будет не с чем */ }
  }, 3000);
}

async function comeBack() {
  clearTimeout(letGoTimer);
  if (es || !streaming) return;
  const was = left;
  left = '';
  connectStream();
  // Пока страницу не видели, машину на стенде могли сменить в другой вкладке:
  // тогда формы здесь — от прежней, и дописывать в них нельзя.
  try {
    const s = await api('/api/session');
    if (state.session && s.turn !== state.session.turn) { adopt(s); return; }
    // Ничего не изменилось — и трогать нечего: курсор остаётся в том поле, из
    // которого ушли за номером в другое окно, раскрытое — раскрытым.
    if (JSON.stringify(s) === was) return;
    accept(s);
  } catch { /* нет связи — об этом скажет сам поток */ }
}

document.addEventListener('visibilitychange', () => { document.visibilityState === 'visible' ? comeBack() : outOfSight(); });
window.addEventListener('pagehide', letGo);
window.addEventListener('pageshow', ev => { if (ev.persisted) comeBack(); });

export function connectStream() {
  streaming = true;
  if (es) es.close();
  // Вкладку могли открыть сразу в фоне — событий об этом не будет.
  if (document.visibilityState === 'hidden') outOfSight();
  es = new EventSource('/api/live/stream');
  es.onmessage = ev => {
    try {
      state.frame = JSON.parse(ev.data);
    } catch { return; }
    if (!state.connected) { state.connected = true; emit('connection', true); }
    emit('frame', state.frame);
  };
  es.onerror = () => {
    if (state.connected) { state.connected = false; emit('connection', false); }
    // EventSource переподключается сам; если сервер перезапущен —
    // заодно перечитаем сессию.
    setTimeout(() => { if (!state.connected) refreshSession().catch(() => {}); }, 1500);
  };
}

// ── Уведомления ──────────────────────────────────────────────────────

// action — { label, run }: кнопка в уведомлении, например «Вернуть».
let toastTimer;
export function toast(msg, bad = false, action = null) {
  const box = document.getElementById('toast');
  // Ошибку экранный диктор зачитывает сразу, обычное сообщение — в паузе.
  box.setAttribute('role', bad ? 'alert' : 'status');
  box.setAttribute('aria-live', bad ? 'assertive' : 'polite');
  box.textContent = msg;
  box.classList.toggle('bad', bad);
  const hide = () => {
    box.classList.remove('show', 'act');
    const b = box.querySelector('button');
    if (b) b.remove();
  };
  if (action) {
    const b = document.createElement('button');
    b.className = 'btn small';
    b.textContent = action.label;
    b.onclick = () => { clearTimeout(toastTimer); hide(); action.run(); };
    box.append(b);
  }
  box.classList.toggle('act', !!action);
  box.classList.add('show');
  clearTimeout(toastTimer);
  // Держится столько, сколько нужно, чтобы прочесть.
  const read = Math.min(12000, 1500 + 55 * msg.length);
  toastTimer = setTimeout(hide, Math.max(read, action ? 9000 : bad ? 5000 : 2600));
}

export const $ = (s, r = document) => r.querySelector(s);
export const $$ = (s, r = document) => [...r.querySelectorAll(s)];

// Перерисовывает, только если нарисовать надо другое: кадры идут десять раз в
// секунду, и подсказка под мышью не успевала бы появиться, а выделенный текст
// сбрасывался бы. Сравнивать с innerHTML нельзя: кавычки и апострофы браузер
// возвращает записанными иначе.
const drawn = new WeakMap();
export function put(el, html) {
  if (drawn.get(el) === html) return;
  drawn.set(el, html);
  el.innerHTML = html;
}

export function h(html) {
  const t = document.createElement('template');
  t.innerHTML = html.trim();
  return t.content.firstElementChild;
}
