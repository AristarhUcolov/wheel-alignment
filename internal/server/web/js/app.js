// Сход-развал — открытый стенд. Каркас интерфейса: шаги, верхняя строка,
// строка функциональных клавиш, боковая панель, язык, настройки.

import { state, on, emit, api, refreshSession, connectStream, toast, newJob, openJob, flushJob, put, $, $$ } from './state.js';
import { t, setLang, translateStatic, lang } from './i18n.js';
import { esc, parseNum, parseAngle } from './fmt.js';
import { loadPrefs, prefs, setPref, flushPrefs } from './prefs.js';
import * as vehicle from './screens/vehicle.js';
import * as prep from './screens/prep.js';
import * as measure from './screens/measure.js';
import * as live from './screens/live.js';
import * as report from './screens/report.js';
import * as journal from './screens/journal.js';
import * as guide from './screens/guide.js';
import * as contrib from './screens/contrib.js';
import * as settings from './screens/settings.js';
import * as support from './screens/support.js';
import { maybeWelcome } from './screens/welcome.js';
import * as phonePanel from './screens/phone.js';
import { openModal, modalOpen } from './modal.js';

const SCREENS = { vehicle, prep, measure, live, report, journal, guide, contrib, settings, support };
const mounted = new Set();

export function go(name, arg) {
  if (!SCREENS[name]) return;
  if (state.screen === 'live' && name !== 'live') closeDrawer();
  state.screen = name;
  const el = document.getElementById('screen-' + name);
  if (!mounted.has(name)) {
    SCREENS[name].mount(el);
    mounted.add(name);
  }
  $$('.screen').forEach(s => s.classList.toggle('active', s === el));
  $$('nav.side button').forEach(b => {
    const on = b.dataset.screen === name;
    b.classList.toggle('active', on);
    if (on) b.setAttribute('aria-current', 'page'); else b.removeAttribute('aria-current');
  });
  if (SCREENS[name].show) SCREENS[name].show(arg);
  if (name !== 'live') $('#main').scrollTop = 0;
  // Фокус остался на элементе скрытого экрана — переносим в начало нового,
  // иначе клавиатура «теряется». С нижней строки — тоже: у той же клавиши на
  // новом экране другое дело.
  const a = document.activeElement;
  if (a && a !== document.body && !a.closest('nav.side, header.top, .drawer, .modal-back') && !el.contains(a)) {
    $('#main').focus({ preventScroll: true });
  }
  renderFkeys();
  renderSteps();
}

$$('nav.side button[data-screen]').forEach(b => b.onclick = () => go(b.dataset.screen));
$('#sideNew').onclick = () => startNewCar();
$('#topPhone').onclick = () => openPhone();

// ── Новая машина ─────────────────────────────────────────────────────

// Прежняя машина уходит в журнал со всеми показаниями, снимками, отметками и
// полями протокола. Ничего не теряется, поэтому и вопросов нет: нажали зря —
// «Вернуть» в уведомлении. Калибровки телефонов и камер, свои допуски и
// настройки остаются.
export async function startNewCar() {
  try {
    const { previous } = await newJob();
    go('vehicle');
    if (previous) toast(t('Новая машина. Прежняя — в журнале, со всеми замерами.'), false, { label: t('Вернуть'), run: () => backTo(previous) });
    else toast(t('Новая машина: найдите её в базе.'));
  } catch (e) { toast(e.message, true); }
}

async function backTo(id) {
  try {
    await openJob(id);
    go('live');
  } catch (e) { toast(e.message, true); }
}

// ── Подключить телефон ───────────────────────────────────────────────

// Из любого места программы, в один щелчок: доступ включается сразу, на
// экране — код для камеры телефона.
export function openPhone() {
  openModal(t('Подключить телефон'), body => phonePanel.render(body, { autoEnable: true }), { wide: true });
}

// Поле числа, в котором не число, — сразу красная рамка, а не молча
// пропавший замер.
document.addEventListener('input', e => {
  const el = e.target;
  if (!el.matches || !el.matches('input[data-num], input[data-angle]')) return;
  const angle = el.matches('[data-angle]');
  const bad = Number.isNaN((angle ? parseAngle : parseNum)(el.value)) && !/^\s*[-−–—+]\s*$/.test(el.value); // минус — ещё не число, но уже не ошибка
  if (bad) el.setAttribute('aria-invalid', 'true'); else el.removeAttribute('aria-invalid');
  el.title = !bad ? '' : angle ? t('Не понял угол — например: -0,5 или -0°30′') : t('Не понял число — например: -0,5 или 0.25');
});
$('#topSettings').onclick = () => go('settings');

// Файл, брошенный мимо поля для снимков, открылся бы вместо программы, а
// вернуться нечем: адресной строки у её окна нет.
for (const type of ['dragover', 'drop']) document.addEventListener(type, e => {
  const field = e.target.closest && e.target.closest('input, textarea');
  if (e.defaultPrevented || (field && !e.dataTransfer.types.includes('Files'))) return;
  e.preventDefault();
  e.dataTransfer.dropEffect = 'none';
});

// ── Ссылки наружу ───────────────────────────────────────────────────

// Внешние ссылки открываются в обычном браузере человека, а не в окне
// программы: там адресная строка, сохранённые входы и привычный браузер.
export function openExternal(url) {
  api('/api/open', { method: 'POST', body: { url } }).catch(() => window.open(url, '_blank', 'noopener'));
}
document.addEventListener('click', e => {
  const a = e.target.closest('a[href^="https://"], a[href^="http://"]');
  if (!a || a.host === location.host) return;
  e.preventDefault();
  openExternal(a.href);
});

// ── Боковая панель ──────────────────────────────────────────────────

let drawerFor = null;
export function openDrawer(html, key = null, refresh = false) {
  const d = $('#drawer');
  const body = $('#drawerBody');
  const scroll = body.scrollTop;
  body.innerHTML = html;
  if (refresh) body.scrollTop = scroll;
  drawerFor = key;
  d.classList.add('open');
  d.setAttribute('aria-hidden', 'false');
  document.querySelector('.app').classList.add('drawer-open');
}
export function closeDrawer() {
  drawerFor = null;
  document.querySelector('.app').classList.remove('drawer-open');
  $('#drawer').classList.remove('open');
  $('#drawer').setAttribute('aria-hidden', 'true');
}
export const drawerKey = () => drawerFor;
$('[data-close-drawer]').onclick = () => { live.closeParam(); };

// ── Верхняя строка ──────────────────────────────────────────────────

function renderTop() {
  const ss = state.session;
  const el = $('#topVehicle');
  if (!ss || !ss.vehicle) {
    el.innerHTML = `<span class="muted">${t('Автомобиль не выбран')}</span>`;
  } else {
    const v = ss.vehicle;
    const lim = ss.limits;
    const limTxt = !lim ? t('допусков нет') : lim.id === v.id ? esc(lim.source_label) : t('допуски: ориентир по классу');
    const title = v.source_kind === 'class_guidance' ? t('Ориентир по классу: {model}', { model: v.model }) : v.title;
    el.innerHTML = `
      <span class="t">${esc(title)}</span>
      <span class="badge ${esc(lim ? lim.source_kind : 'catalog')}">${limTxt}</span>
      ${ss.scope ? `<span class="badge">${ss.scope === 'front' ? t('только передняя ось') : t('только задняя ось')}</span>` : ''}
      <span class="s">${esc(t('перед: {front} · зад: {rear}', { front: ss.front_suspension.name, rear: ss.rear_suspension.name })
        + (ss.rim_diameter_in ? ' · ' + t('обод {rim}″', { rim: ss.rim_diameter_in }) : ''))}</span>`;
    el.title = title;
  }
}

// Датчик, который молчит давно, просто сняли, и в шапке он только теснит название
// машины; в списке телефонов он остаётся. Больше четырёх сразу не показываем.
const GONE_AFTER = 300, MAX_PILLS = 4; // с, штук

function renderSources() {
  const f = state.frame;
  const el = $('#topSources');
  if (!state.connected) {
    put(el, `<span class="src-pill off">${t('нет связи')}</span>`);
    return;
  }
  const src = ((f && f.sources) || []).filter(s => s.online || s.age_s < GONE_AFTER)
    .sort((a, b) => Number(b.online) - Number(a.online));
  const label = s => s.name + (s.wheel ? ' · ' + s.wheel : '');
  const pill = (on, text, hint) => `<span class="src-pill ${on ? 'on' : 'off'}" title="${esc(hint)}">${esc(text)}</span>`;
  const shown = src.length > MAX_PILLS ? src.slice(0, MAX_PILLS - 1) : src, rest = src.slice(shown.length);
  put(el, !src.length
    ? `<span class="src-pill">${t('датчиков нет')}</span>`
    : shown.map(s => pill(s.online, label(s), s.detail || '')).join('')
      + (rest.length ? pill(rest.some(s => s.online), `+${rest.length}`, rest.map(label).join(', ')) : ''));
}

function tickClock() {
  const d = new Date();
  $('#clock').textContent = d.toLocaleTimeString(lang === 'en' ? 'en-GB' : 'ru-RU');
}
setInterval(tickClock, 1000);

// Пройденные шаги отмечаются в списке слева — видно, что сделано и что дальше.
function renderSteps() {
  const ss = state.session || {};
  const f = state.frame;
  const done = {
    vehicle: !!ss.vehicle,
    measure: !!(f && f.measured > 0),
    live: !!(f && f.measured > 0 && f.has_limits && f.overall === 'good'),
    report: !!ss.has_after,
  };
  $$('nav.side .side-steps button').forEach(b => {
    const d = !!done[b.dataset.screen];
    b.classList.toggle('done', d && !b.classList.contains('active'));
  });
}

// В узком окне от кнопок шагов остаются номера — подписи уходят в подсказки.
function navTitles() {
  $$('nav.side button').forEach(b => {
    const span = b.querySelector('span');
    if (span) b.title = span.textContent;
  });
}

// ── Язык ────────────────────────────────────────────────────────────

export async function switchLang(l) {
  if (l === lang) return;
  try {
    await flushPrefs();
    await api('/api/lang', { method: 'POST', body: { lang: l } });
    // Перезагрузка — самый надёжный способ перевести всё сразу, включая
    // то, что уже пришло с сервера.
    location.reload();
  } catch (e) { toast(e.message, true); }
}

function renderLangs() {
  $$('#langs button').forEach(b => {
    b.classList.toggle('on', b.dataset.lang === lang);
    b.setAttribute('aria-pressed', b.dataset.lang === lang ? 'true' : 'false');
    b.onclick = () => switchLang(b.dataset.lang);
  });
}

// ── Функциональные клавиши ──────────────────────────────────────────

function fkeysFor(screen) {
  const common = [{ k: 'F1', label: t('Инструкция'), run: () => go('guide') }];
  const ss = state.session || {};
  if (screen === 'live') {
    const view = state.liveView;
    return [
      ...common,
      { k: 'F2', label: t('Сменить вид'), run: () => live.cycleView() },
      { k: 'F3', label: t('Передняя ось'), run: () => live.setView('front'), on: view === 'front' },
      { k: 'F4', label: t('Задняя ось'), run: () => live.setView('rear'), on: view === 'rear' },
      { k: 'F5', label: ss.has_before ? t('Снимок «после»') : t('Снимок «до»'), run: () => snapshot(ss.has_before ? 'after' : 'before') },
      { k: 'F6', label: t('Отчёт'), run: () => go('report') },
      { k: 'F7', label: t('Звук'), run: () => live.toggleSound(), on: prefs.sound },
      { k: 'F8', label: t('Голос'), run: () => live.toggleVoice(), on: prefs.voice },
      { k: 'F9', label: ss.sim_running ? t('Стоп демо') : t('Демо'), run: toggleSim, on: ss.sim_running },
      ...(ss.sim_running ? [{ k: 'F10', label: ss.sim_auto ? t('Стоп авторегулировки') : t('Авторегулировка'), run: toggleAuto, on: ss.sim_auto }] : []),
    ];
  }
  const next = { vehicle: 'prep', prep: 'measure', measure: 'live', report: null }[screen];
  const names = { prep: t('Подготовка'), measure: t('Замер'), live: t('Регулировка') };
  return [
    ...common,
    { k: 'F2', label: t('Автомобиль'), run: () => go('vehicle'), on: screen === 'vehicle' },
    { k: 'F3', label: t('Подготовка'), run: () => go('prep'), on: screen === 'prep' },
    { k: 'F4', label: t('Замер'), run: () => go('measure'), on: screen === 'measure' },
    { k: 'F5', label: t('Регулировка'), run: () => go('live') },
    { k: 'F6', label: t('Отчёт'), run: () => go('report'), on: screen === 'report' },
    ...(next ? [{ k: 'F12', label: t('Далее: {step}', { step: names[next] }), run: () => go(next) }] : []),
  ];
}

let currentFkeys = [];
export function renderFkeys() {
  currentFkeys = fkeysFor(state.screen);
  const bar = $('#fkeys'), at = document.activeElement;
  const pressed = bar.contains(at) ? at.dataset.k : ''; // нажали с клавиатуры — фокус останется на этой клавише
  bar.classList.toggle('many', currentFkeys.length > 8);
  put(bar, currentFkeys.map(f =>
    `<button class="fkey${f.on ? ' on' : ''}" data-k="${f.k}" title="${esc(f.k + ' — ' + f.label)}"${f.on !== undefined ? ` aria-pressed="${f.on ? 'true' : 'false'}"` : ''}><kbd>${f.k}</kbd><span>${esc(f.label)}</span></button>`).join(''));
  const again = pressed && !bar.contains(at) && $(`[data-k="${pressed}"]`, bar);
  if (again) again.focus({ preventScroll: true });
}
$('#fkeys').onclick = e => {
  const b = e.target.closest('.fkey'), f = b && currentFkeys.find(x => x.k === b.dataset.k);
  if (f) f.run();
};

document.addEventListener('keydown', e => {
  const fkey = /^F([1-9]|1[0-2])$/.test(e.key);
  if (fkey) e.preventDefault(); // F5 не должен перезагружать окно, F3 — открывать поиск
  if (document.querySelector('.modal-back') || modalOpen()) return; // окно поверх ведёт себя само
  if (fkey) {
    const f = currentFkeys.find(x => x.k === e.key);
    if (f && !e.repeat) f.run(); // клавишу держат — нажали всё равно один раз
    return;
  }
  if (e.key === 'Escape') { live.closeParam(); return; }
  // Демонстрация: стрелками «крутим» выбранный угол.
  if (state.screen === 'live' && state.selected && state.session && state.session.sim_running &&
      !['INPUT', 'SELECT', 'TEXTAREA'].includes(document.activeElement.tagName)) {
    const step = e.shiftKey ? 0.25 : 0.05;
    if (e.key === 'ArrowRight' || e.key === 'ArrowUp') { e.preventDefault(); live.simAdjust(state.selected, step); }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') { e.preventDefault(); live.simAdjust(state.selected, -step); }
  }
});

export async function toggleSim() {
  const running = state.session && state.session.sim_running;
  try {
    await api('/api/sim', { method: 'POST', body: { action: running ? 'stop' : 'start' } });
    await refreshSession();
    if (!running) {
      toast(t('Демонстрация запущена. Нажмите на любой угол, чтобы узнать, как его регулировать.'));
      if (state.screen !== 'live') go('live');
    }
  } catch (e) { toast(e.message, true); }
}

async function toggleAuto() {
  const auto = state.session && state.session.sim_auto;
  try {
    if (!auto && !(state.session && state.session.limits)) {
      toast(t('Для демонстрации регулировки выберите автомобиль или ориентир по классу — нужно знать, куда крутить.'), true);
      return;
    }
    await api('/api/sim', { method: 'POST', body: { action: auto ? 'auto_off' : 'auto_on' } });
    await refreshSession();
    if (!auto) toast(t('Смотрите: сначала задняя ось, потом кастер, развал и в конце схождение.'));
  } catch (e) { toast(e.message, true); }
}

let beforeAt = 0;
export async function snapshot(label) {
  // F5 нажали дважды подряд: второе нажатие пришлось бы уже на «после».
  if (label === 'after' && Date.now() - beforeAt < 1000) return;
  try {
    await flushJob(); // последняя набранная цифра — тоже в снимок
    await api('/api/live/snapshot', { method: 'POST', body: { label } });
    if (label === 'before') beforeAt = Date.now();
    await refreshSession();
    toast(label === 'before'
      ? t('Снимок «до» сохранён. Регулируйте — затем F5 для снимка «после».')
      : t('Снимок «после» сохранён — отчёт готов (F6).'));
  } catch (e) { toast(e.message, true); }
}

// Автоматическое обновление признака «авторегулировка закончилась».
setInterval(() => {
  if (state.session && state.session.sim_auto) refreshSession().catch(() => {});
}, 2000);

// ── Запуск ──────────────────────────────────────────────────────────

on('session', () => { renderTop(); renderFkeys(); renderSteps(); });
on('frame', () => { renderSources(); renderSteps(); });
on('connection', () => { renderSources(); });
on('fkeys', renderFkeys);
on('prefs', () => renderFkeys());

(async function start() {
  // Настройки — первыми: тема и масштаб применяются до первой отрисовки.
  await loadPrefs();
  state.units = prefs.units;
  state.liveView = prefs.liveView;
  try {
    await refreshSession();
  } catch (e) {
    toast(e.message, true);
  }
  // Язык — до того, как смонтирован хоть один экран.
  setLang(state.session ? state.session.lang : 'ru');
  document.title = t('Сход-развал — открытый стенд');
  translateStatic();
  navTitles();
  renderLangs();
  renderTop();
  tickClock();
  connectStream();
  const want = location.hash.replace('#', '');
  go(SCREENS[want] ? want : (state.session && state.session.vehicle ? 'live' : 'vehicle'));
  if (prefs.welcomed) sayNoWindow(); else maybeWelcome();
})();

// Своё окно не открылось — почему, сказать один раз; подробности в настройках.
async function sayNoWindow() {
  if (prefs.noEngineTold) return;
  const about = await api('/api/about').catch(() => ({}));
  if (!about.engine) return;
  setPref('noEngineTold', true);
  toast(t('Своё окно не открылось, поэтому программа работает в браузере.'), false,
    { label: t('Подробнее'), run: () => go('settings') });
}

window.addEventListener('hashchange', () => {
  const want = location.hash.replace('#', '');
  if (SCREENS[want]) go(want);
});

export { emit };
