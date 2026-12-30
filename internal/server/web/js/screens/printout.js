// Распечатка со стенда: числа с листа СТО — на экран программы. Она скажет, что
// из них в допуске, что каждое значит и что с ним делать; с них же можно
// продолжить регулировку самому.
//
// Листы печатают по-разному: «0°30′», «-0 30», «0,50», схождение — в градусах
// или в миллиметрах. Рядом с каждым полем видно, как программа поняла число.

import { state, on, api, toast, h, $, $$ } from '../state.js';
import { WHEELS, esc, parseNum, parseAngle, fmtDM, fmtDeg, fmtMM, statusText, inches } from '../fmt.js';
import { t } from '../i18n.js';
import { prefs, setPref } from '../prefs.js';
import { later, sendNow, flushForm } from '../form.js';
import { rimIn, rimBox, bindRim, syncRim } from '../rim.js';

const given = v => v !== null && v !== undefined;
const FIELDS = ['camber', 'caster', 'sai', 'toe'];
const TOTAL = { front: 'front_total_toe', rear: 'rear_total_toe' };

// { wheels: { FL: { camber, … } }, front_total_toe, rear_total_toe } — в градусах;
// toe_rim_in — обод, на котором посчитаны градусы схождения, если на листе оно в
// миллиметрах.
let sheet = null, sheetRim = 0;
// Поле → текст, как его набрали: ушли на другой экран, вернулись — на листе то же
// самое, понятное и нет.
let typed = {};
on('job', () => { sheet = null; typed = {}; });

function load() {
  if (sheet && sheetRim === rimIn()) return sheet;
  const p = (state.session && state.session.printout) || {};
  sheetRim = rimIn();
  sheet = { wheels: {}, front_total_toe: p.front_total_toe ?? null, rear_total_toe: p.rear_total_toe ?? null, toe_rim_in: p.toe_rim_in || 0 };
  for (const w of WHEELS) {
    const d = (p.wheels || {})[w.key] || {};
    sheet.wheels[w.key] = {};
    for (const f of FIELDS) sheet.wheels[w.key][f] = d[f] ?? null;
  }
  return sheet;
}

const rimMM = () => inches(rimIn());
const toeMM = () => prefs.sheetToe === 'mm';
const deg = rad => rad * 180 / Math.PI;
const mmOf = text => parseNum(String(text).replace(/\s*(мм|mm)\.?\s*$/i, ''));

// Поле → число в градусах: пусто — null, непонятно — NaN. Миллиметры, пока не
// известен обод, тоже не число.
function read(text, isToe) {
  if (!isToe || !toeMM()) return parseAngle(text);
  const mm = mmOf(text);
  return mm === null ? null : rimIn() ? deg(Math.atan(mm / rimMM())) : NaN;
}

// Число из прошлого раза — в том виде, в каком его ввели бы: целые минуты
// минутами, остальное долями градуса, ничего не округляя заметно.
function write(v, isToe) {
  if (!given(v)) return '';
  if (isToe && toeMM()) return rimIn() ? String(Math.round(rimMM() * Math.tan(v * Math.PI / 180) * 100) / 100) : '';
  const min = Math.abs(v) * 60;
  return Math.abs(min - Math.round(min)) < 0.01 ? fmtDM(v) : String(Math.round(v * 1000) / 1000);
}

// Что стоит в поле: набранное, пока число на листе не сменилось без него.
function textOf(name, v, isToe) {
  if (name in typed && (!given(v) || Math.abs(read(typed[name], isToe) - v) < 1e-3)) return typed[name];
  delete typed[name];
  return write(v, isToe);
}

function send() {
  later('sheet', async () => {
    const s = load();
    const body = { wheels: {} };
    for (const w of WHEELS) {
      const d = Object.fromEntries(Object.entries(s.wheels[w.key]).filter(([, v]) => given(v)));
      if (Object.keys(d).length) body.wheels[w.key] = d;
    }
    for (const k of Object.values(TOTAL)) if (given(s[k])) body[k] = s[k];
    if (s.toe_rim_in) body.toe_rim_in = s.toe_rim_in;
    if (state.session) state.session.printout = body;
    try {
      await api('/api/live/printout', { method: 'POST', body });
    } catch (e) { toast(e.message, true); }
  });
}

// Поле листа и место его числа.
const isToe = inp => inp.dataset.sheet === 'toe' || !inp.dataset.wheel;
const cell = (s, inp) => (inp.dataset.wheel ? s.wheels[inp.dataset.wheel] : s);
const nameOf = inp => (inp.dataset.wheel ? inp.dataset.sheet + '_' + inp.dataset.wheel : inp.dataset.sheet);

// true — число стало другим.
function take(inp) {
  const s = load(), at = cell(s, inp), was = at[inp.dataset.sheet], v = read(inp.value, isToe(inp));
  const now = at[inp.dataset.sheet] = Number.isFinite(v) ? v : null;
  if (inp.value.trim()) typed[nameOf(inp)] = inp.value; else delete typed[nameOf(inp)];
  if (isToe(inp)) s.toe_rim_in = toeMM() ? rimIn() : 0;
  return now !== was;
}

// Прочесть набранное заново: узнали обод.
function retake(body) {
  const changed = $$('[data-sheet]', body).filter(inp => nameOf(inp) in typed).map(take);
  if (changed.some(Boolean)) send();
}

// Обод вписали или исправили. На бумаге те же миллиметры, а градусы — другие:
// их пересчитала программа. Схождение, набранное раньше обода, читаем теперь.
export function sync(body) {
  if (!sheet || sheetRim === rimIn()) return;
  syncRim(body);
  const s = load();
  for (const inp of $$('[data-sheet]', body).filter(isToe)) {
    const v = cell(s, inp)[inp.dataset.sheet];
    if (given(v) && (rimIn() || !toeMM()) && !(Math.abs(read(inp.value, true) - v) < 1e-3)) inp.value = textOf(nameOf(inp), v, true);
  }
  retake(body);
  update(body);
}

// Строки листа, для которых нет полей: названия — как их печатают стенды.
const otherLines = () => `<details class="help"><summary>${t('Что значат остальные строки листа')}</summary><div><ul class="plain">
  <li><b>Cross Camber, Cross Caster</b> — ${t('разница левого и правого колеса. Вписывать не нужно: программа считает её сама.')}</li>
  <li><b>Thrust Angle</b> — ${t('угол тяги: куда толкает машину задняя ось. Программа считает его из схождения задних колёс; хорошо, когда он около нуля.')}</li>
  <li><b>Steer Ahead</b> — ${t('половина разницы схождения передних колёс. Не ноль — на прямой руль стоит криво.')}</li>
  <li><b>Included Angle</b> — ${t('поперечный наклон оси вместе с развалом. Слева и справа отличается больше чем на 1° — погнута деталь, и регулировкой это не исправить.')}</li>
  <li><b>Turning Angle Diff., Toe-out on Turns</b> — ${t('насколько по-разному повёрнуты колёса в повороте. Влево и вправо должно быть одинаково; разница больше 1° — погнут поворотный рычаг.')}</li>
  <li><b>Setback</b> — ${t('одно колесо оси стоит дальше назад, чем другое. Не регулируется; большой сдвиг бывает после удара или от сдвинутого подрамника.')}</li>
  <li><b>Wheelbase, Trackwidth, Lateral Offset, Axle Offset</b> — ${t('база, колея и смещение осей: как оси стоят под кузовом. Тоже не регулируются — по ним ищут следы удара.')}</li>
  <li><b>Ride Height</b> — ${t('высота кузова. Просели пружины — изменятся и развал, и схождение: сначала пружины, потом регулировка.')}</li>
  <li><b>Maximum Steer</b> — ${t('на сколько градусов колесо поворачивается до упора.')}</li>
</ul></div></details>`;

export function render(body) {
  const scope = (state.session && state.session.scope) || '';
  const s = load();
  body.innerHTML = '';
  const axle = a => {
    const [l, r] = WHEELS.filter(w => (w.front ? 'front' : 'rear') === a);
    const cell = (w, f, label) => `<label class="cell"><input type="text" data-sheet="${f}" data-wheel="${w.key}" value="${esc(textOf(`${f}_${w.key}`, s.wheels[w.key][f], f === 'toe'))}"
      aria-label="${esc(`${label}, ${w.name}`)}" autocomplete="off"><small data-read="${f}_${w.key}"></small></label>`;
    const row = (f, label, note = '') => `<div class="lab">${label}${note ? `<small>${note}</small>` : ''}</div>${cell(l, f, label)}${cell(r, f, label)}`;
    return `<div class="wcard" data-axle="${a}">
      <h3>${a === 'front' ? t('Передняя ось') : t('Задняя ось')}</h3>
      <div class="sheet-grid">
        <span></span><b>${t('Левое')}</b><b>${t('Правое')}</b>
        ${row('camber', t('Развал'), 'Camber')}
        ${a === 'front' ? row('caster', t('Кастер'), 'Caster') + row('sai', t('Попер. наклон оси'), 'SAI, KPI') : ''}
        ${row('toe', t('Схождение'), 'Toe')}
        <div class="lab">${t('Схождение, сумма')}<small>Total toe</small></div>
        <label class="cell both"><input type="text" data-sheet="${TOTAL[a]}" value="${esc(textOf(TOTAL[a], s[TOTAL[a]], true))}"
          aria-label="${esc(`${t('Схождение, сумма')}, ${a === 'front' ? t('Передняя ось') : t('Задняя ось')}`)}" autocomplete="off">
          <small data-read="${TOTAL[a]}">${t('если по колёсам не дано')}</small></label>
      </div></div>`;
  };
  body.append(h(`<div>
    <div class="panel">
      <h2>${t('Числа с листа СТО')}</h2>
      <p>${t('Перепишите, что есть на листе, — пустые поля не мешают. Программа сравнит с допусками, а на экране «Регулировка» нажмите на любой угол: там написано, что он значит и чем регулируется.')}</p>
      <ul class="plain">
        <li>${t('Пишите как напечатано: 0°30′, -0 30 или -0,50. Полградуса — это 30 минут, а «0,30» — только 18: под полем видно, как программа поняла число.')}</li>
        <li>${t('На листе два столбца, «до» и «после»? Впишите первый и нажмите «Зафиксировать «до»», потом второй — и «Зафиксировать «после»»: отчёт их сравнит.')}</li>
      </ul>
      <div class="ways"><div class="way"><span id="wayS">${t('Схождение на листе')}</span>
        <div class="seg" role="group" aria-labelledby="wayS">
          <button data-stoe="deg" aria-pressed="${!toeMM()}">${t('в градусах')}</button>
          <button data-stoe="mm" aria-pressed="${toeMM()}">${t('в миллиметрах')}</button></div></div>
      </div>
      ${toeMM() ? rimBox('sRim') : ''}
      ${otherLines()}
    </div>
    <div class="wheelgrid">${['front', 'rear'].filter(a => !scope || a === scope).map(axle).join('')}</div>
    <div class="actions"><button class="btn danger" id="sClear">${t('Очистить лист')}</button></div>
  </div>`));

  // Переключатель говорит, что напечатано на листе: набранное остаётся тем же,
  // только читается иначе.
  $$('[data-stoe]', body).forEach(b => b.onclick = () => {
    if (toeMM() === (b.dataset.stoe === 'mm')) return;
    setPref('sheetToe', b.dataset.stoe);
    if ($$('[data-sheet]', body).filter(isToe).map(take).some(Boolean)) send();
    render(body);
    $(`[data-stoe="${b.dataset.stoe}"]`, body).focus({ preventScroll: true });
  });
  $$('[data-sheet]', body).forEach(inp => {
    inp.addEventListener('input', () => { take(inp); send(); update(body); });
    inp.addEventListener('change', () => sendNow('sheet'));
  });
  bindRim(body);
  $('#sClear', body).onclick = async () => {
    if (!confirm(t('Очистить лист? Его числа уйдут и с экрана регулировки.'))) return;
    try {
      await flushForm(); // число, набранное только что, не должно прийти после очистки
      await api('/api/live/clear', { method: 'POST', body: { source: 'printout' } });
      if (state.session) state.session.printout = null;
      sheet = null;
      typed = {};
      render(body);
    } catch (e) { toast(e.message, true); }
  };
  retake(body);
  update(body);
}

// Под полем — как понято число и что о нём говорят допуски.
export function update(body) {
  const s = load();
  const P = (state.frame && state.frame.params) || {};
  $$('[data-read]', body).forEach(el => {
    const inp = el.parentElement.querySelector('input');
    const v = cell(s, inp)[inp.dataset.sheet], inMM = isToe(inp) && toeMM();
    const bad = inp.value.trim() !== '' && !given(v);
    if (bad) inp.setAttribute('aria-invalid', 'true'); else inp.removeAttribute('aria-invalid');
    let text = '', cls = '';
    if (bad) {
      text = inMM && !rimIn() && Number.isFinite(mmOf(inp.value)) ? t('сначала впишите размер обода') : t('не понял — например: -0°30′ или -0,5');
      cls = 'bad';
    } else if (given(v)) {
      text = `= ${inMM && rimIn() ? `${fmtMM(rimMM() * Math.tan(v * Math.PI / 180))} = ${fmtDM(v)}` : `${fmtDM(v)} = ${fmtDeg(v)}`}`;
      const p = P[el.dataset.read];
      if (p && p.has && p.src === 'printout' && p.status && p.status !== 'no_spec') { text += ` · ${statusText(p.status)}`; cls = p.status; }
    } else if (!inp.dataset.wheel) text = t('если по колёсам не дано');
    if (el.textContent !== text) el.textContent = text;
    el.className = cls;
  });
}
