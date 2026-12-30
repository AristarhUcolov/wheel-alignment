// Форматирование углов и общие справочники интерфейса.
// Вся математика — на стороне Go; здесь только показ.

import { t, lang } from './i18n.js';

// Названия колёс — геттерами: язык выбирается после загрузки модуля.
export const WHEELS = [
  { key: 'FL', get name() { return t('Переднее левое'); }, front: true, left: true },
  { key: 'FR', get name() { return t('Переднее правое'); }, front: true, left: false },
  { key: 'RL', get name() { return t('Заднее левое'); }, front: false, left: true },
  { key: 'RR', get name() { return t('Заднее правое'); }, front: false, left: false },
];

// Колёса, о которых идёт речь: вся машина или одна ось.
export const wheelsOf = scope => WHEELS.filter(w => !scope || (scope === 'front') === w.front);

// Короткие подписи параметров для табло. Полные подписи приходят с сервера.
const PARAM = {
  camber: () => t('Развал'),
  toe: () => t('Схождение'),
  caster: () => t('Кастер'),
  sai: () => t('Попер. наклон оси'),
  front_total_toe: () => t('Схождение Σ'),
  rear_total_toe: () => t('Схождение Σ'),
  front_cross_camber: () => t('Развал Δ'),
  rear_cross_camber: () => t('Развал Δ'),
  front_cross_caster: () => t('Кастер Δ'),
  thrust_angle: () => t('Угол тяги'),
};

export function paramKind(key) {
  const i = key.lastIndexOf('_');
  const tail = key.slice(i + 1);
  if (['FL', 'FR', 'RL', 'RR'].includes(tail)) return key.slice(0, i);
  return key;
}
export function paramWheel(key) {
  const tail = key.slice(key.lastIndexOf('_') + 1);
  return WHEELS.find(w => w.key === tail) || null;
}
export const isToeKey = key => key.startsWith('toe_') || key.endsWith('_total_toe');

export function shortLabel(key) {
  const f = PARAM[paramKind(key)];
  return f ? f() : key;
}

// Угол в виде +0°23′ — так печатают все сервисные мануалы.
export function fmtDM(deg, { sign = true } = {}) {
  if (deg === null || deg === undefined || Number.isNaN(deg)) return '—';
  const neg = deg < 0;
  const a = Math.abs(deg);
  let d = Math.floor(a);
  let m = Math.round((a - d) * 60);
  if (m === 60) { d++; m = 0; }
  const s = sign ? (neg && (d || m) ? '−' : '+') : (neg ? '−' : '');
  return `${s}${d}°${String(m).padStart(2, '0')}′`;
}

export function fmtDeg(deg, digits = 2) {
  if (deg === null || deg === undefined || Number.isNaN(deg)) return '—';
  const v = deg.toFixed(digits);
  if (Number(v) === 0) return `0.${'0'.repeat(digits)}°`;
  return (deg > 0 ? '+' : '−') + Math.abs(deg).toFixed(digits) + '°';
}

export function fmtMM(mm, digits = 1) {
  if (mm === null || mm === undefined || Number.isNaN(mm)) return '—';
  const v = Math.abs(mm).toFixed(digits);
  if (Number(v) === 0) return t('{v} мм', { v: `0.${'0'.repeat(digits)}` });
  return t('{v} мм', { v: (mm > 0 ? '+' : '−') + v });
}

// Значение параметра в выбранных единицах. Миллиметры — только для
// схождения и только если сервер знает диаметр обода.
export function fmtParam(key, p, units) {
  if (!p || !p.has) return '— — —';
  // «≈» — показание грубое: браузер телефона округляет датчик наклона.
  const about = p.rough ? '≈ ' : '';
  if (units === 'mm' && isToeKey(key) && p.mm !== undefined && p.mm !== null) return about + fmtMM(p.mm);
  return about + (units === 'deg' ? fmtDeg(p.v) : fmtDM(p.v));
}

// Насколько может ошибиться грубое показание. У разницы бортов ошибка своя,
// её не подписываем: хватит «≈».
export function roughBy(key, p) {
  if (!p || !p.has || !p.rough) return '';
  const kind = paramKind(key);
  return kind === 'camber' ? t('±0,5°') : kind === 'caster' ? t('±1°') : '';
}

export function fmtRangeParam(key, spec, units, rimMM) {
  if (!spec) return '';
  if (units === 'mm' && isToeKey(key) && rimMM > 0) {
    const mm = d => rimMM * Math.tan(d * Math.PI / 180);
    return `${fmtMM(mm(spec.min))} … ${fmtMM(mm(spec.max))}`;
  }
  const f = units === 'deg' ? fmtDeg : fmtDM;
  return `${f(spec.min)} … ${f(spec.max)}`;
}

export function specValue(key, deg, units, rimMM) {
  if (units === 'mm' && isToeKey(key) && rimMM > 0) return fmtMM(rimMM * Math.tan(deg * Math.PI / 180));
  return units === 'deg' ? fmtDeg(deg) : fmtDM(deg);
}

// Сколько осталось до границы допуска. Округлённое до нуля «+0°00′» читалось
// бы как «уже в допуске», хотя граница ещё не пройдена, — поэтому меньше
// единицы показа пишется как «< 0°01′».
export function fmtGap(key, deg, units, rimMM) {
  const mm = units === 'mm' && isToeKey(key) && rimMM > 0;
  const tiny = mm ? Math.abs(rimMM * Math.tan(deg * Math.PI / 180)) < 0.05
    : units === 'deg' ? Math.abs(deg) < 0.005 : Math.abs(deg) < 1 / 120;
  if (tiny && deg !== 0) return '< ' + (mm ? t('{v} мм', { v: '0.1' }) : units === 'deg' ? '0.01°' : '0°01′');
  return specValue(key, deg, units, rimMM);
}

export function statusText(s) {
  return {
    good: t('в допуске'),
    marginal: t('у границы допуска'),
    bad: t('вне допуска'),
    no_spec: t('допуск не задан'),
  }[s] || '';
}

export function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

export const inches = d => d * 25.4;

// Как давно: у записанного показания и у работы в журнале.
export function fmtAge(s) {
  if (!(s >= 0)) return '';
  if (s < 90) return t('только что');
  if (s < 5400) return t('{n} мин назад', { n: Math.round(s / 60) });
  if (s < 129600) return t('{n} ч назад', { n: Math.round(s / 3600) });
  return t('{n} дн. назад', { n: Math.round(s / 86400) });
}

export const fmtDay = at => new Date(at).toLocaleDateString(lang === 'en' ? 'en-GB' : 'ru-RU', { day: 'numeric', month: 'long', year: 'numeric' });

// Откуда показание — для подписи у колеса.
export function srcName(id) {
  if (!id) return '';
  if (id === 'sim') return t('демо');
  if (id === 'manual') return t('вручную');
  if (id === 'printout') return t('распечатка');
  if (id.startsWith('phone')) return t('телефон');
  if (id.startsWith('sensor:')) return t('датчик');
  if (id === 'optical' || id === 'camera-live') return t('камера');
  return id;
}

// Число так, как его набирают люди: «-0,5» и «−0.5», с пробелами — одно и то
// же. Пусто — null, непонятно — NaN. Поля чисел в интерфейсе — текстовые:
// поле type=number в русской Windows молча отбрасывает «0.5» с точкой.
export function parseNum(s) {
  if (s === null || s === undefined) return null;
  const v = String(s).trim().replace(/[−–—]/g, '-').replace(/[\s\u00a0]/g, '').replace(',', '.');
  if (v === '') return null;
  return /^[+-]?(\d+(\.\d*)?|\.\d+)$/.test(v) ? Number(v) : NaN;
}

// Угол так, как его печатают в руководствах и на распечатках: «0°30'»,
// «-0 30», «-0:30», «+1°15′», «0,5». Минуты — это не десятые доли градуса:
// 0°30' = 0,5°. Пусто — null, непонятно — NaN.
export function parseAngle(s) {
  if (s === null || s === undefined) return null;
  s = String(s).trim().replace(/[−–—]/g, '-').replace(',', '.');
  if (!s) return null;
  const m = s.match(/^([+-]?)\s*(\d+(?:\.\d+)?)\s*(?:°|º|:|град\.?|гр\.?|deg\.?|\s)\s*(\d+(?:\.\d+)?)?\s*['′’]?\s*$/);
  if (m && m[3] !== undefined) {
    const v = parseFloat(m[2]) + parseFloat(m[3]) / 60;
    return m[1] === '-' ? -v : v;
  }
  const d = s.match(/^([+-]?)\s*(\d+(?:\.\d+)?|\.\d+)\s*°?$/);
  if (d) return d[1] === '-' ? -parseFloat(d[2]) : parseFloat(d[2]);
  const mm = s.match(/^([+-]?)\s*(\d+(?:\.\d+)?)\s*['′’]$/);
  if (mm) { const v = parseFloat(mm[2]) / 60; return mm[1] === '-' ? -v : v; }
  return NaN;
}

// Шина по размеру с боковины или по измеренному диаметру в мм:
// { d — наружный диаметр, мм; rim — обод, дюймы или null }. Непонятно — null.
//
// Понимает метрические размеры («175/70 R13», «205/65/15», «R16 205/55»,
// «P205/65R15», «185 R14C», «500/70-508»), внедорожные («31x10.5 R15»),
// дюймовые («8.25R20», «6.45-13», «11R22.5») и советские, всё в миллиметрах
// («240R508», «155-330», «1200x500-508»). Где профиль не написан, высота взята
// обычной для таких шин. Ошибка в несколько процентов диаметра — это столько
// же процентов схождения, доли минуты.
export function parseTyre(s) {
  const v = String(s || '').trim().toUpperCase().replace(/,/g, '.').replace(/Р/g, 'R').replace(/[ХXЗZ×*]/g, c => (c === 'З' || c === 'Z' ? '' : 'X'))
    .replace(/^R?\s*(\d{2}(?:\.\d)?)\s+(\d{3}\s*\/\s*\d{2,3})(?![\d/]).*$/, '$2 R$1').replace(/^(?:LT|ST|P|T|R)\s*(?=\d)/, '');
  // Обод — в дюймах или в миллиметрах: 508 — это 20″. «R225» — потерянная точка.
  const inch = n => (n < 100 ? +n : n < 250 ? n / 10 : Math.round(n / 25.4 * 2) / 2);
  const ok = rim => rim >= 8 && rim <= 30;
  const size = (rim, w, profile) => ({ d: rim * 25.4 + 2 * w * profile, rim });
  let m = v.match(/^(\d{3})\s*[/X\s-]?\s*(\d{2,3})\s*[/X\s-]*[RDB]?\s*(\d{3}|\d{2}(?:\.\d)?)(?!\d)/);
  if (m && m[2] >= 20 && m[2] <= 105 && ok(inch(m[3]))) return size(inch(m[3]), +m[1], m[2] / 100);
  m = v.match(/^(\d{3})\s*[-\sR]\s*(\d{3})(?!\d)/);
  if (m && m[2] >= 250 && m[2] <= 640) return size(inch(m[2]), +m[1], m[2] >= 400 ? 0.96 : 0.88);
  m = v.match(/^(\d{3})\s*[-\s]*R?\s*(\d{2}(?:\.\d)?)(?!\d)/);
  if (m && ok(+m[2])) return size(+m[2], +m[1], 0.8);
  m = v.match(/^(\d{1,2}(?:\.\d{1,2})?)\s*[-\sR]\s*R?\s*(\d{3}|\d{2}(?:\.5)?)(?![\d.])/);
  if (m && m[1] >= 4 && m[1] <= 18 && inch(m[2]) >= 10 && inch(m[2]) <= 25) {
    const rim = inch(m[2]);
    return size(rim, m[1] * 25.4, rim % 1 ? 0.86 : rim >= 16 ? 1.05 : 0.93);
  }
  m = v.match(/^(\d{2}(?:\.\d+)?)\s*X\s*[\d.]+\s*[-\s]*R?\s*(\d{2}(?:\.\d)?)(?!\d)/);
  if (m && ok(+m[2])) return { d: m[1] * 25.4, rim: +m[2] };
  m = v.match(/^(\d{3,4})\s*X\s*(\d{3})\s*[-\s]*R?\s*(\d{3}|\d{2})(?!\d)/);
  if (m && m[1] <= 1700 && ok(inch(m[3]))) return { d: +m[1], rim: inch(m[3]) };
  const n = parseNum(v.replace(/\s*(ММ|MM)$/, ''));
  return Number.isFinite(n) && n >= 300 && n <= 1400 ? { d: n, rim: null } : null;
}
