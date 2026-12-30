// Мишени и откалиброванные камеры — что о них помнит программа. Нужно всем
// вкладкам экрана «Камера и мишени».

import { api, h, $ } from './state.js';
import { WHEELS, parseNum } from './fmt.js';
import { t } from './i18n.js';

// Набор: мишень каждого колеса, мишени на полу, камеры. Приходит с сервера.
export let kit = null;
export const loadKit = async () => (kit = await api('/api/optical/live'));
export const saveKit = async patch => (kit = await api('/api/optical/live', { method: 'POST', body: patch }));

export const boardName = b => t('{c}×{r}, клетка {s} мм', { c: b.cols, r: b.rows, s: b.square_mm });

// Размер мишени — три числа. id полей: приставка и C, R или S.
export const SIZE = [['cols', 'C', () => t('Углов в ряду')], ['rows', 'R', () => t('Рядов')], ['square_mm', 'S', () => t('Клетка, мм')]];
export const sizeInput = ([key, tail, name], id, b, label = '') =>
  `<input type="text" inputmode="decimal" data-num id="${id}${tail}" value="${b ? b[key] : ''}"${label ? ` aria-label="${label}: ${name()}"` : ''}>`;

// Непонятное число уходит нулём: сервер скажет, чего не хватает.
export function readBoard(root, id) {
  const [cols, rows, square] = SIZE.map(([, tail]) => parseNum($(`#${id}${tail}`, root).value) || 0);
  return { cols: Number.isInteger(cols) ? cols : 0, rows: Number.isInteger(rows) ? rows : 0, square_mm: square };
}

const code = b => `${b.cols}x${b.rows}x${b.square_mm}`;

// Какая мишень на снимках: обычно своя у этого колеса, но бывает и другая.
// own — чья выбрана сама собой, пока человек не выбрал иначе.
export function boardPicker(id, label, own) {
  const el = h(`<div class="boardpick">
    <label class="f">${label}<select id="${id}"></select></label>
    <div class="cols3 hidden">${SIZE.map(f => `<label class="f">${f[2]()}${sizeInput(f, id + '-', kit.wheel_targets[own()])}</label>`).join('')}</div>
  </div>`);
  const sel = $('select', el), size = $('.cols3', el);
  let chosen = false;
  const show = () => size.classList.toggle('hidden', sel.value !== 'other');
  el.sync = () => {
    const was = sel.value, mine = new Map();
    for (const w of WHEELS) {
      const b = kit.wheel_targets[w.key];
      mine.set(code(b), { b, of: [...((mine.get(code(b)) || {}).of || []), w.name.toLowerCase()] });
    }
    sel.innerHTML = [...mine].map(([v, { b, of }]) => `<option value="${v}">${boardName(b)}${of.length === 1 ? ' — ' + of[0] : ''}</option>`).join('')
      + `<option value="other">${t('другая…')}</option>`;
    sel.value = chosen && (was === 'other' || mine.has(was)) ? was : code(kit.wheel_targets[own()]);
    show();
  };
  sel.onchange = () => { chosen = true; show(); };
  el.board = () => {
    if (sel.value === 'other') return readBoard(el, id + '-');
    return Object.values(kit.wheel_targets).find(b => code(b) === sel.value);
  };
  el.sync();
  return el;
}
