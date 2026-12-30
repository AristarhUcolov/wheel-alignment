// Размер обода. От него зависит, сколько градусов в миллиметре у края обода, а
// база его почти никогда не даёт: одну модель выпускают на разных. Поэтому там,
// где без него не обойтись, программа спрашивает — и не подставляет «обычный»:
// у автобуса схождение вышло бы в полтора раза больше настоящего.

import { state, updateSession, saveJob, toast, $, $$ } from './state.js';
import { parseNum, parseTyre, wheelsOf, inches } from './fmt.js';
import { t } from './i18n.js';
import { flushForm } from './form.js';
import { openModal } from './modal.js';

// Обод машины на стенде, дюймы. 0 — не известен.
export const rimIn = () => (state.session && state.session.rim_diameter_in) || 0;

// Диаметр, на котором показаны миллиметры, — во время демонстрации это обод
// учебной машины. 0 — миллиметров нет, только градусы.
export const rimMM = () => inches((state.session && state.session.rim_shown_in) || 0);

// Размер так, как его читают с колеса: «15», «22,5», «R15C», «5.5Jx14» или
// «6,5x16» с обода или вся надпись с шины — «205/65 R15». Пусто — обод не
// известен, непонятно — null.
export function parseRim(text) {
  const s = String(text || '').trim();
  if (!s) return { rim: 0 };
  const stamp = s.match(/^(\d{1,2})(?:[.,]\d+|\s*½|\s*1\/2)?\s*J*\s*[xх×*]\s*(\d{2}(?:[.,]5)?)(?!\d)/i);
  const rim = stamp && stamp[1] < 16 ? parseNum(stamp[2]) : parseNum(s.replace(/^[RР]\s*(?=\d)/i, '').replace(/\s*(?:[CС]|["″”'’]{1,2}|дюйм[а-я]*\.?|in(?:ch(?:es)?)?\.?)$/i, ''));
  if (rim >= 8 && rim <= 30) return { rim };
  const tyre = parseTyre(s);
  return tyre && tyre.rim >= 8 && tyre.rim <= 30 ? { rim: tyre.rim, tyre: s } : null;
}

export async function setRim(rim) {
  try {
    await flushForm(); // числа, набранные только что, пересчитает вместе с остальными
    await updateSession({ rim_diameter_in: rim });
    return true;
  } catch (e) { toast(e.message, true); return false; }
}

// ── Поле ─────────────────────────────────────────────────────────────

// Само число в поле ставит syncRim.
export const rimInput = (id, attrs = '') => `<input type="text" data-rim id="${id}" placeholder="205/65 R15" autocomplete="off"${attrs}>`;

// Поле со строкой под ним: где взять размер, пока его нет, и зачем он.
export const rimBox = id => `<div class="rim-box" data-rim-box>
    <label class="f tyre-size">${t('Обод, дюймы')} ${rimInput(id, ` aria-describedby="${id}Note"`)}</label>
    <p data-rim-note id="${id}Note" aria-live="polite"></p></div>`;

// quiet — размер здесь просто один из размеров машины: не вписан — и ладно.
function note(inp, bad = false) {
  const box = inp.closest('[data-rim-box]');
  const el = $('[data-rim-note]', box), quiet = box.dataset.rimBox === 'quiet', rim = rimIn();
  if (bad) inp.setAttribute('aria-invalid', 'true'); else inp.removeAttribute('aria-invalid');
  el.className = bad ? (quiet ? 'error' : 'danger-box') : rim || quiet ? 'muted small' : 'warn';
  el.textContent = bad ? t('Не понял размер обода. Напишите дюймы — 15 или 22,5 — или размер шины с боковины: 205/65 R15.')
    : rim ? t('По этому размеру миллиметры переводятся в градусы. Не тот обод — исправьте.')
      : quiet ? t('На боковине шины: «205/65 R15» — это 15. Нужен, если меряете в миллиметрах.')
        : t('Впишите размер обода: без него миллиметры не перевести в градусы. Он написан на боковине шины: «205/65 R15» — это 15.');
}

// Поля — как в программе; то, в котором сейчас печатают, не трогаем.
export function syncRim(root) {
  $$('[data-rim]', root).forEach(inp => {
    if (inp === document.activeElement) return;
    inp.value = rimIn() || '';
    note(inp);
  });
}

// false — не понял или программа не приняла.
async function commit(inp) {
  const r = parseRim(inp.value);
  if (!r) { note(inp, true); return false; }
  inp.value = r.rim || '';
  const notes = (state.session && state.session.notes) || {};
  if (r.tyre && !notes.tyre) saveJob({ notes: { ...notes, tyre: r.tyre } }); // пригодится для рулетки
  const ok = r.rim === rimIn() || await setRim(r.rim);
  note(inp);
  return ok;
}

// Размер принимается, когда поле оставили, а не на каждой цифре: от него
// пересчитывается всё, а «2» — ещё не «22,5».
export function bindRim(root) {
  syncRim(root);
  $$('[data-rim]', root).forEach(inp => inp.addEventListener('change', () => commit(inp)));
}

// Спросить там, где без размера дальше нельзя.
export function askRim(then = () => {}) {
  openModal(t('Размер обода'), (body, close) => {
    body.innerHTML = `${rimBox('rimAsk')}
      <div class="actions"><button class="btn primary" data-ok>${t('Готово')}</button></div>`;
    syncRim(body);
    const inp = $('#rimAsk', body);
    const ok = async () => {
      if (!await commit(inp) || !rimIn()) { inp.focus(); return; }
      close();
      then();
    };
    $('[data-ok]', body).onclick = ok;
    inp.onkeydown = e => { if (e.key === 'Enter') { e.preventDefault(); ok(); } };
  });
  $('#rimAsk').focus({ preventScroll: true });
}

// ── Чего ждут введённые миллиметры ───────────────────────────────────

const given = v => v !== null && v !== undefined;

// 'rim' — размера обода, 'tyre' — размера шины, '' — ничего не ждут. До тех пор
// эти числа есть только в форме, на экран регулировки им не попасть.
export function awaited() {
  const ss = state.session || {};
  const wheels = wheelsOf(ss.scope).map(w => (ss.manual || {})[w.key]).filter(Boolean);
  const axles = ['front', 'rear'].filter(a => !ss.scope || a === ss.scope).map(a => (ss.axles || {})[a])
    .filter(a => a && !a.off && given(a.front_mm) && given(a.rear_mm));
  if (!rimIn() && (axles.some(a => !given(a.span_mm)) || wheels.some(d =>
    (d.toe_by !== 'tape' && given(d.toe_front_mm) && given(d.toe_rear_mm) && !d.toe_span_mm)
    || (d.camber_by === 'plumb' && given(d.plumb_top_mm) && given(d.plumb_bottom_mm) && !d.plumb_span_mm)))) return 'rim';
  return axles.some(a => a.span_mm === 0) ? 'tyre' : '';
}
