// Настройки интерфейса: тема, размер текста, палитра, единицы, звук и голос,
// данные мастерской для протокола.
//
// Хранятся в файле настроек программы (/api/settings), а не в хранилище
// браузера: то привязано к порту, на котором открылся интерфейс, и теряется,
// как только порт сменится.

import { api, emit } from './state.js';

const DEFAULTS = {
  theme: 'dark',        // dark — как стенд; light — для яркого света; contrast — высокий контраст
  size: 'normal',       // normal | large | xlarge — масштаб всего интерфейса
  palette: 'standard',  // standard — зелёный/красный; cb — синий/оранжевый, различим при дальтонизме
  motion: 'auto',       // auto — как в системе; reduce — без анимации и мигания
  units: 'dm',          // dm — ° ′; deg — 0.00°; mm — схождение в мм
  sound: false,         // звуковые сигналы при регулировке
  voice: false,         // озвучивать выбранный угол
  voiceName: '',        // голос системы; пусто — первый подходящий по языку
  voiceRate: 1,
  workshop: { name: '', contacts: '', who: '' },
  welcomed: false,      // приветствие уже показано
  noEngineTold: false,  // сказано, почему программа открылась в браузере, а не в окне
  recent: [],           // последние выбранные автомобили
  method: 'manual',     // способ замера: manual | phone | optical | printout | sensor | demo
  camberBy: 'gauge',    // развал руками: gauge — угломер, plumb — отвес
  toeBy: 'string',      // схождение руками: string — струны, tape — рулетка между колёсами
  sheetToe: 'deg',      // схождение в распечатке со стенда: deg | mm
  liveView: 'overview', // вид экрана регулировки: overview | front | rear
  helper: {},           // помощник «сколько крутить»: «машина|угол» → градусов на шаг регулятора
};

// Помощник помнит не больше стольких регуляторов — самые старые забываются.
const HELPER_MAX = 150;

export const ZOOM = { normal: 1, large: 1.15, xlarge: 1.3 };

export const prefs = structuredClone(DEFAULTS);

function merge(src) {
  if (!src || typeof src !== 'object') return;
  for (const k of Object.keys(DEFAULTS)) {
    if (src[k] === undefined || src[k] === null) continue;
    if (k === 'workshop') prefs.workshop = { ...DEFAULTS.workshop, ...(src.workshop || {}) };
    else if (k === 'helper') prefs.helper = typeof src.helper === 'object' ? { ...src.helper } : {};
    else prefs[k] = src[k];
  }
}

// Старые версии хранили часть настроек в браузере, а это хранилище привязано
// к порту и теряется вместе с ним. Переносим то, что там есть, один раз —
// настройки из файла программы важнее.
function legacy() {
  const out = {};
  const get = k => { try { const v = localStorage.getItem('wa.' + k); return v === null ? undefined : JSON.parse(v); } catch { return undefined; } };
  for (const [k, from] of [['units', 'units'], ['method', 'method'], ['liveView', 'liveView'], ['helper', 'helper']]) {
    const v = get(from);
    if (v !== undefined) out[k] = v;
  }
  return out;
}

export async function loadPrefs() {
  let fromServer = null;
  try {
    const r = await api('/api/settings');
    fromServer = r && r.ui && Object.keys(r.ui).length ? r.ui : null;
  } catch { /* без настроек — значения по умолчанию */ }
  const old = legacy();
  merge(old);
  merge(fromServer);
  applyPrefs();
  // Перенесённое из браузера — сразу в файл, чтобы не зависеть от порта.
  if (Object.keys(old).some(k => !fromServer || fromServer[k] === undefined)) persist();
  return prefs;
}

let timer = null;
function persist() {
  clearTimeout(timer);
  timer = setTimeout(() => {
    timer = null;
    api('/api/settings', { method: 'POST', body: { ui: prefs } }).catch(() => {});
  }, 300);
}
// Сменили настройку и сразу закрыли окно — дослать.
window.addEventListener('beforeunload', () => {
  if (timer) navigator.sendBeacon('/api/settings', new Blob([JSON.stringify({ ui: prefs })], { type: 'application/json' }));
});

// Записать немедленно — перед перезагрузкой страницы (смена языка).
export async function flushPrefs() {
  clearTimeout(timer);
  timer = null;
  try { await api('/api/settings', { method: 'POST', body: { ui: prefs } }); } catch { /* без сохранения */ }
}

export function setPref(key, value) {
  prefs[key] = value;
  applyPrefs();
  persist();
  emit('prefs', key);
}

export function setWorkshop(field, value) {
  prefs.workshop = { ...prefs.workshop, [field]: value };
  persist();
}

export function rememberVehicle(id) {
  if (!id) return;
  prefs.recent = [id, ...prefs.recent.filter(x => x !== id)].slice(0, 6);
  persist();
}

// Помощник «сколько крутить»: что узнали о регуляторе этой машины. null —
// забыть. Без перерисовки экранов: меняется только панель угла.
export function setHelper(key, value) {
  const h = { ...prefs.helper };
  delete h[key];
  if (value) h[key] = value;
  const keys = Object.keys(h);
  for (const k of keys.slice(0, Math.max(0, keys.length - HELPER_MAX))) delete h[k];
  prefs.helper = h;
  persist();
}

export function resetPrefs() {
  const keep = {
    welcomed: true, noEngineTold: prefs.noEngineTold, recent: prefs.recent, workshop: prefs.workshop, helper: prefs.helper,
    method: prefs.method, camberBy: prefs.camberBy, toeBy: prefs.toeBy, sheetToe: prefs.sheetToe,
  };
  Object.assign(prefs, structuredClone(DEFAULTS), keep);
  applyPrefs();
  persist();
  emit('prefs', '*');
}

export const zoom = () => ZOOM[prefs.size] || 1;

// Применить к странице: тема и палитра — атрибутами, масштаб — через zoom
// (вместе с размерами окна меняются и раскладки для узкого и широкого экрана).
export function applyPrefs() {
  const html = document.documentElement;
  html.dataset.theme = prefs.theme;
  html.dataset.palette = prefs.palette;
  html.style.setProperty('--zoom', String(zoom()));
  html.classList.toggle('reduce-motion', prefs.motion === 'reduce');
  layoutClasses();
}

function layoutClasses() {
  const html = document.documentElement;
  const w = window.innerWidth / zoom();
  html.classList.toggle('narrow', w < 1150);
  html.classList.toggle('wide', w >= 1300);
}
window.addEventListener('resize', layoutClasses);

export const reducedMotion = () => prefs.motion === 'reduce' ||
  (prefs.motion === 'auto' && window.matchMedia('(prefers-reduced-motion: reduce)').matches);
