// Замер руками: развал угломером или отвесом, схождение струнами или рулеткой
// между колёсами, кастер — развалом при повороте колеса.
//
// Каждое число сразу уходит в программу, и она хранит форму в файле работы.
// Стёртое или непонятное число уходит и с экрана регулировки: там только то,
// что написано здесь.

import { state, on, api, saveJob, toast, h, $, $$ } from '../state.js';
import { WHEELS, wheelsOf, esc, parseNum, parseAngle, parseTyre, fmtDM, fmtDeg } from '../fmt.js';
import { t } from '../i18n.js';
import { prefs, setPref } from '../prefs.js';
import { figure } from '../illus.js';
import { later, sendNow, flushForm } from '../form.js';
import { rimIn, setRim, rimBox, bindRim, syncRim } from '../rim.js';

const GAUGE = ['camber', 'camber_180'];
const PLUMB = ['plumb_top_mm', 'plumb_bottom_mm', 'plumb_top_180_mm', 'plumb_bottom_180_mm'];
const STRING = ['toe_front_mm', 'toe_rear_mm'];
const TAPE = ['front_mm', 'rear_mm'];
const SWEEP = ['sweep_out', 'sweep_in'];
const AXLES = ['front', 'rear'];

const given = v => v !== null && v !== undefined;
const any = (d, fields) => fields.some(f => given(d[f]));
const finite = v => (Number.isFinite(v) ? v : null);
const num = s => finite(parseNum(s));
const deg = s => finite(parseAngle(s)); // «0,5», «0°30′», «0 30» — как показывает прибор
const isAngle = k => GAUGE.includes(k) || SWEEP.includes(k) || k === 'half_sweep';
const axleOf = w => (w.front ? 'front' : 'rear');
const axleName = a => (a === 'front' ? t('Передняя ось') : t('Задняя ось'));

let form = null; // всё введённое, числами
let mode = null; // чем меряют: { camber: gauge | plumb, toe: string | tape }
let showTape = null; // обновить подсказки у рулетки, если она на экране
on('job', () => { form = mode = null; });

// Числа этой формы поменяли не в ней: развал пришёл со снимков.
export function reload() { form = mode = null; }

function load() {
  if (form) return form;
  const ss = state.session || {};
  form = { wheels: {}, axles: {}, span: null };
  for (const w of WHEELS) {
    const d = (ss.manual || {})[w.key] || {};
    const f = { invert_gauge: !!d.invert_gauge, camber_by: d.camber_by || '', toe_by: d.toe_by || '', toe_span_mm: d.toe_span_mm || 0, string_inside: !!d.string_inside };
    for (const k of [...GAUGE, ...PLUMB, ...STRING, ...SWEEP, 'half_sweep']) f[k] = d[k] ?? null;
    if (given(d.plumb_span_mm)) form.span = d.plumb_span_mm;
    form.wheels[w.key] = f;
  }
  for (const a of AXLES) {
    const d = (ss.axles || {})[a] || {};
    form.axles[a] = { front_mm: d.front_mm ?? null, rear_mm: d.rear_mm ?? null, off: !!d.off };
  }
  return form;
}

// Чем мерили эту машину, а если ещё ничем — как привык этот человек.
function modes() {
  if (mode) return mode;
  const f = load(), ws = Object.values(f.wheels), ax = Object.values(f.axles);
  const strings = ws.some(d => !d.toe_by && any(d, STRING));
  mode = {
    camber: ws.some(d => d.camber_by === 'plumb') ? 'plumb' : ws.some(d => any(d, GAUGE)) ? 'gauge' : prefs.camberBy,
    toe: ax.some(a => !a.off && any(a, TAPE)) ? 'tape' : strings ? 'string' : ax.some(a => any(a, TAPE)) ? 'tape' : prefs.toeBy,
  };
  return mode;
}

const notes = () => ({ ...((state.session && state.session.notes) || {}) });
const saveNote = (k, v) => saveJob({ notes: { ...notes(), [k]: v } });

// ── Отправка ─────────────────────────────────────────────────────────

function wheelBody(key) {
  const f = load(), d = f.wheels[key];
  const body = { wheel: key, replace: true, invert_gauge: d.invert_gauge };
  if (d.camber_by) body.camber_by = d.camber_by;
  if (d.toe_by) body.toe_by = d.toe_by;
  for (const k of [...GAUGE, ...PLUMB, ...STRING, ...SWEEP]) if (given(d[k])) body[k] = d[k];
  if (any(d, PLUMB) && given(f.span)) body.plumb_span_mm = f.span;
  if (any(d, STRING)) {
    if (d.toe_span_mm) body.toe_span_mm = d.toe_span_mm;
    if (d.string_inside) body.string_inside = true;
  }
  if (any(d, SWEEP)) body.half_sweep = d.half_sweep ?? 20;
  return body;
}

function sendWheel(key) {
  later('wheel-' + key, async () => {
    const body = wheelBody(key);
    if (state.session) state.session.manual = { ...state.session.manual, [key]: body };
    try {
      await api('/api/live/manual', { method: 'POST', body });
    } catch (e) { toast(`${WHEELS.find(x => x.key === key).name}: ${e.message}`, true); }
  });
}

const tapeAt = () => (notes().tape_at === 'rim' ? 'rim' : 'tyre');

function axleBody(axle) {
  const d = load().axles[axle];
  const body = { axle };
  for (const k of TAPE) if (given(d[k])) body[k] = d[k];
  if (!any(d, TAPE)) return body;
  if (d.off) body.off = true;
  // Ноль — размер шины ещё не вписан: числа хранятся и ждут его, на экран
  // регулировки без него им не попасть.
  if (tapeAt() === 'tyre') body.span_mm = (parseTyre(notes().tyre) || { d: 0 }).d;
  return body;
}

function sendAxle(axle) {
  later('axle-' + axle, async () => {
    const body = axleBody(axle);
    if (state.session) state.session.axles = { ...state.session.axles, [axle]: body };
    try {
      await api('/api/live/axle', { method: 'POST', body });
    } catch (e) { toast(`${axleName(axle)}: ${e.message}`, true); }
  });
}

// Схождение оси — либо со струн, либо с рулетки. Что ввели последним, то и на
// экране; числа другого способа остаются в форме.
function useStrings(axle) {
  const f = load();
  for (const w of WHEELS.filter(x => axleOf(x) === axle)) {
    if (f.wheels[w.key].toe_by) { f.wheels[w.key].toe_by = ''; sendWheel(w.key); }
  }
  if (!f.axles[axle].off && any(f.axles[axle], TAPE)) { f.axles[axle].off = true; sendAxle(axle); }
}

function useTape(axle) {
  const f = load();
  f.axles[axle].off = false;
  for (const w of WHEELS.filter(x => axleOf(x) === axle)) {
    const d = f.wheels[w.key];
    if (!d.toe_by && any(d, STRING)) { d.toe_by = 'tape'; sendWheel(w.key); }
  }
  sendAxle(axle);
}

// ── Экран ────────────────────────────────────────────────────────────

const input = (attr, value) => `<input type="text" inputmode="decimal" data-num ${attr} value="${given(value) ? value : ''}">`;
const angleInput = (attr, value) => `<input type="text" data-angle ${attr} value="${angleText(value)}" autocomplete="off">`;

// Угол — каким его ввели: десятичным, а если с минутами и ровно он не
// записывается, то с минутами.
function angleText(v) {
  if (!given(v)) return '';
  const short = Math.round(v * 1000) / 1000, min = Math.abs(v) * 60;
  return Math.abs(v - short) > 1e-9 && Math.abs(min - Math.round(min)) < 1e-6 ? fmtDM(v) : String(short);
}

const seg = (id, label, attr, options, current) => `
  <div class="way"><span id="${id}">${label}</span>
    <div class="seg" role="group" aria-labelledby="${id}">${options.map(([v, name]) =>
      `<button data-${attr}="${v}" aria-pressed="${v === current}">${name}</button>`).join('')}</div></div>`;

const more = (id, title, note, body, cls = 'panel') => `
  <details class="${cls}"${id ? ` id="${id}"` : ''}>
    <summary>${title}${note ? ` <span class="muted">${note}</span>` : ''}</summary>${body}</details>`;

function howTo(m, scope) {
  const steps = [
    m.camber === 'plumb'
      ? t('Развал — повесьте отвес снаружи колеса, напротив центра, чтобы нитка не касалась шины. Линейкой измерьте от нитки до закраины обода вверху и внизу. Затем прокатите машину на пол-оборота колеса и повторите у тех же меток — программа усреднит и уберёт биение диска.')
      : t('Развал — угломер на обод (не на резину), «плюс», когда верх колеса наклонён наружу. Затем прокатите машину на пол-оборота колеса и снова приложите угломер к тому же месту обода — программа усреднит и уберёт биение диска.'),
    m.toe === 'tape'
      ? t('Схождение — поставьте мелом по метке на оба колеса оси: спереди, на высоте центра колеса. Измерьте между ними рулеткой. Прокатите машину на пол-оборота, чтобы те же метки ушли назад на ту же высоту, и измерьте снова.')
      : t('Схождение — от струны до края обода спереди и сзади колеса, строго на высоте центра ступицы.'),
  ];
  if (scope !== 'rear') steps.push(t('Кастер (по желанию, нужны поворотные круги) — развал при повороте колеса на 20° наружу и 20° внутрь.'));
  return steps.map(s => `<li>${s}</li>`).join('');
}

const TOE_NOTE = () => ({
  string: t('Струны показывают схождение каждого колеса отдельно: видно и куда смотрит задняя ось, и ровно ли встанет руль.'),
  tape: t('Рулетка даёт сумму схождения оси — от неё зависит износ шин. Но какое из колёс повёрнуто, она не скажет: ровно ли стоит руль, видно только на ходу.'),
});

// shown — обновить показания рядом с полями: форма только что нарисована.
export function render(body, shown) {
  const ss = state.session || {};
  const scope = ss.scope || '';
  const m = modes(), f = load();
  const wheels = wheelsOf(scope);
  const n = notes();
  const heavy = scope === 'rear' || (ss.vehicle && ['truck', 'bus'].includes(ss.vehicle.class));
  const again = sel => {
    const top = $('#main').scrollTop;
    render(body, shown);
    $('#main').scrollTop = top;
    const el = sel && $(sel, body);
    if (el) el.focus({ preventScroll: true });
  };

  body.innerHTML = '';
  body.append(h(`<div>
    <div class="panel">
      <div class="ways">
        ${seg('wayC', t('Развал меряю'), 'camber', [['gauge', t('угломером')], ['plumb', t('отвесом и линейкой')]], m.camber)}
        ${seg('wayT', t('Схождение меряю'), 'toe', [['string', t('струной вдоль бортов')], ['tape', t('рулеткой между колёсами')]], m.toe)}
      </div>
      <p class="muted small">${TOE_NOTE()[m.toe]}</p>
      <h2>${t('Как мерить')}</h2>
      <ol class="plain">${howTo(m, scope)}</ol>
      <p class="muted small">${t('Каждое введённое число сразу уходит на экран регулировки и сохраняется — закроете программу, откроете снова, всё на месте. Меряете после поворота регулятора — вводите новое число, стрелка сдвинется. Стёрли число — оно уйдёт и с экрана.')}
        ${m.camber === 'gauge' || scope !== 'rear' ? t('Углы пишите, как показывает прибор: -0,5 или -0°30′ — это одно и то же.') : ''}</p>
      <details class="figs"><summary>${t('Рисунки: как приложить и откуда мерить')}</summary>
        <div class="illus-row">${m.camber === 'plumb' ? figure('plumb') : figure('bar')}${m.toe === 'tape' ? figure('tape') : figure('strings')}${figure('runout')}</div></details>
    </div>
    ${m.toe === 'string' ? stringBox(ss, scope) : ''}
    ${m.toe === 'string' || m.camber === 'plumb' ? `<div class="panel">${rimBox('mRim')}</div>` : ''}
    <div class="wheelgrid">${wheels.map(w => wheelCard(w, f.wheels[w.key], m)).join('')}</div>
    ${m.toe === 'tape' ? tapeBox(scope, f, n) : ''}
    ${m.camber === 'plumb' ? spanBox(f) : ''}
    ${scope !== 'rear' ? more('', t('Кастер: куда поворачивать руль'), '', `
      <p class="muted small">${t('Колёса на поворотных кругах, педаль тормоза зажата упором. Для левого колеса «наружу» — руль влево, для правого — вправо. Угол поворота колеса читайте по шкале круга.')}</p>
      <div class="illus-row">${figure('steer', { arg: 'left', caption: false })}${figure('steer', { arg: 'right', caption: false })}${figure('pedal')}</div>`)
    + more('tootBox', t('Углы поворота колёс'), t('— по желанию: найти погнутый поворотный рычаг'), `
      <p class="muted small">${t('На поворотных кругах поверните руль так, чтобы наружное колесо встало ровно на 20°, и запишите, сколько показывает круг под внутренним. Потом то же в другую сторону. Внутреннее колесо обычно поворачивается на 1–4° больше наружного; главное — чтобы влево и вправо было одинаково (методика ASE).')}</p>
      <div class="cols3">
        <label class="f">${t('Руль влево: правое на 20°, левое показывает, °')}${angleInput('data-note="toot_l"', null)}</label>
        <label class="f">${t('Руль вправо: левое на 20°, правое показывает, °')}${angleInput('data-note="toot_r"', null)}</label>
      </div>
      <div id="tootRes" class="res"></div>`) : ''}
    ${heavy ? more('tandemBox', t('Соседние оси грузовика или прицепа: параллельны ли'), t('— по желанию'), `
      <p class="muted small">${t('Рулеткой измерьте расстояние между центрами ступиц двух соседних осей — слева и справа. Оси параллельны, когда расстояния равны. Перекошенная ось тянет в сторону и быстро стирает шины, даже если схождение у неё верное.')}</p>
      <div class="cols3">
        <label class="f">${t('Слева, мм')}${input('data-note="tandem_l"', null)}</label>
        <label class="f">${t('Справа, мм')}${input('data-note="tandem_r"', null)}</label>
        <label class="f">${t('Между левой и правой точками, мм')}${input('data-note="tandem_track"', null)}</label>
      </div>
      <div id="tandemRes" class="res"></div>`) : ''}
    <div class="actions"><button class="btn danger" id="mClear">${t('Очистить все поля')}</button></div>
  </div>`));

  $$('[data-camber]', body).forEach(b => b.onclick = () => {
    m.camber = b.dataset.camber;
    setPref('camberBy', m.camber);
    again(`[data-camber="${m.camber}"]`);
  });
  $$('[data-toe]', body).forEach(b => b.onclick = () => {
    m.toe = b.dataset.toe;
    setPref('toeBy', m.toe);
    again(`[data-toe="${m.toe}"]`);
  });

  $$('.wcard[data-w]', body).forEach(card => bindWheel(card, m, again));
  if (m.toe === 'tape') bindTape(body, again); else showTape = null;
  const span = $('#plumbSpan', body);
  if (span) span.oninput = () => {
    f.span = num(span.value);
    for (const w of WHEELS) if (any(f.wheels[w.key], PLUMB)) sendWheel(w.key);
    sync(body);
  };
  if (m.toe === 'string') bindStringBox(body);
  bindRim(body);
  sync(body);

  $$('[data-note]', body).forEach(inp => {
    inp.value = n[inp.dataset.note] ?? '';
    inp.oninput = () => { saveNote(inp.dataset.note, inp.value); tootCheck(body); tandemCheck(body); };
  });
  tootCheck(body);
  tandemCheck(body);
  shown();
  if (n.toot_l || n.toot_r) { const b = $('#tootBox', body); if (b) b.open = true; }
  if (n.tandem_l || n.tandem_r) { const b = $('#tandemBox', body); if (b) b.open = true; }

  $('#mClear', body).onclick = async () => {
    if (!confirm(t('Очистить все введённые вручную числа? Они уйдут и с экрана регулировки.'))) return;
    try {
      await flushForm(); // число, набранное только что, не должно прийти после очистки
      await api('/api/live/clear', { method: 'POST', body: { source: 'manual' } });
      if (state.session) { state.session.manual = {}; state.session.axles = {}; }
      const keep = notes();
      for (const k of ['toot_l', 'toot_r', 'tandem_l', 'tandem_r', 'tandem_track']) delete keep[k];
      saveJob({ box: {}, notes: keep });
      form = null;
      render(body, shown);
    } catch (e) { toast(e.message, true); }
  };
}

// Обод вписали или исправили — здесь, на шаге «Автомобиль», по размеру шины.
// Обновляем только то, что от него зависит: в соседнем поле уже могут печатать.
export function sync(body) {
  const top = $('#mRim', body), span = $('#plumbSpan', body);
  // Отвесу обод не нужен, когда расстояние между точками измерили сами.
  if (top) top.closest('[data-rim-box]').dataset.rimBox = modes().toe === 'string' || !given(load().span) ? '' : 'quiet';
  syncRim(body);
  if (span) {
    const rim = rimIn(), d = Math.round(rim * 25.4 + 35);
    span.placeholder = rim ? d : '';
    $('small', span.parentElement).textContent = rim
      ? t('Пусто — края обода {rim}″: {d} мм. Если меряли не по самым краям, впишите своё.', { rim, d })
      : t('Пусто — края обода. Если меряли не по самым краям, впишите своё расстояние.');
  }
  if (showTape) showTape();
}

// ── Колесо ───────────────────────────────────────────────────────────

function wheelCard(w, d, m) {
  const fld = (k, label) => `<label class="f">${label}${(isAngle(k) ? angleInput : input)(`data-f="${k}"`, d[k])}</label>`;
  // Числа способа, который сейчас на экране не используется: без пояснения
  // непонятно, почему они есть, а стрелка стоит в другом месте.
  const camberIdle = m.camber === 'gauge' ? d.camber_by === 'plumb' && any(d, GAUGE) : !d.camber_by && any(d, PLUMB);
  const toeIdle = m.toe === 'string' && d.toe_by === 'tape' && any(d, STRING);
  const idle = (what, text) => `<p class="idle">${text} <button class="linklike" data-use="${what}">${t('Взять эти числа')}</button></p>`;
  return `<div class="wcard" data-w="${w.key}">
    <h3><span>${w.name}</span><span class="live-mini" data-mini="${w.key}"></span></h3>
    ${m.camber === 'plumb' ? `
    <div class="pair">${fld('plumb_top_mm', t('До обода вверху, мм'))}${fld('plumb_bottom_mm', t('До обода внизу, мм'))}</div>
    <div class="pair">${fld('plumb_top_180_mm', t('Через ½ оборота: вверху, мм'))}${fld('plumb_bottom_180_mm', t('Через ½ оборота: внизу, мм'))}</div>
    ${camberIdle ? idle('camber', t('Развал на экране — с угломера.')) : ''}` : `
    <div class="pair">${fld('camber', t('Развал, °'))}${fld('camber_180', t('Он же через ½ оборота, °'))}</div>
    <label class="chk small muted"><input type="checkbox" data-f="invert_gauge"${d.invert_gauge ? ' checked' : ''}>
      <span>${t('Угломер показывает наоборот (наклон наружу — минус)')}</span></label>
    ${camberIdle ? idle('camber', t('Развал на экране — с отвеса.')) : ''}`}
    ${m.toe === 'string' ? `
    <div class="pair">${fld('toe_front_mm', t('Струна → обод спереди, мм'))}${fld('toe_rear_mm', t('Струна → обод сзади, мм'))}</div>
    ${toeIdle ? idle('toe', t('Схождение на экране — с рулетки.')) : ''}` : ''}
    ${w.front ? `
    <details class="sweep"${any(d, SWEEP) ? ' open' : ''}>
      <summary>${t('Кастер — развал при повороте колеса')}</summary>
      <div class="pair">${fld('sweep_out', t('Колесо повёрнуто НАРУЖУ, °'))}${fld('sweep_in', t('Колесо повёрнуто ВНУТРЬ, °'))}</div>
      <label class="f">${t('На сколько градусов поворачивали в каждую сторону')}${angleInput('data-f="half_sweep"', d.half_sweep ?? 20)}</label>
      <small class="dim">${w.key === 'FL'
        ? t('«Наружу» для левого колеса — руль влево, «внутрь» — руль вправо.')
        : t('«Наружу» для правого колеса — руль вправо, «внутрь» — руль влево.')}</small>
    </details>` : ''}
  </div>`;
}

function bindWheel(card, m, again) {
  const w = WHEELS.find(x => x.key === card.dataset.w);
  const d = load().wheels[w.key];
  $$('input', card).forEach(inp => {
    const k = inp.dataset.f;
    inp.addEventListener('input', () => {
      if (k === 'invert_gauge') d.invert_gauge = inp.checked;
      else d[k] = (isAngle(k) ? deg : num)(inp.value);
      // Что вводят, тем и меряют — пока в другом способе пусто или его бросили.
      if (GAUGE.includes(k) && any(d, GAUGE)) d.camber_by = '';
      if (PLUMB.includes(k) && any(d, PLUMB)) d.camber_by = 'plumb';
      if (STRING.includes(k)) {
        d.toe_span_mm = 0;
        d.string_inside = false;
        useStrings(axleOf(w));
      }
      sendWheel(w.key);
    });
    inp.addEventListener('change', () => sendNow('wheel-' + w.key));
  });
  $$('[data-use]', card).forEach(b => b.onclick = () => {
    if (b.dataset.use === 'camber') { d.camber_by = m.camber === 'plumb' ? 'plumb' : ''; sendWheel(w.key); }
    else useStrings(axleOf(w));
    again(`.wcard[data-w="${w.key}"] input`);
  });
}

const spanBox = f => `<div class="panel narrow-panel"><label class="f">${t('Между верхней и нижней точками на ободе, мм')}
    ${input('id="plumbSpan"', f.span)}<small></small></label></div>`;

// ── Рулетка между колёсами ───────────────────────────────────────────

function tapeBox(scope, f, n) {
  const at = tapeAt();
  const axles = AXLES.filter(a => !scope || a === scope);
  return `<div class="panel" id="tapeBox">
    <h2>${t('Схождение рулеткой')}</h2>
    <div class="ways">
      ${seg('wayM', t('Метки стоят'), 'at', [['tyre', t('на протекторе шины')], ['rim', t('на краях обода')]], at)}
      ${at === 'tyre' ? `<label class="f tyre-size">${t('Размер шины, как на боковине')}
        <input type="text" id="tyreSize" value="${esc(n.tyre || '')}" placeholder="175/70 R13" autocomplete="off"></label>` : ''}
    </div>
    ${at === 'rim' ? rimBox('tRim') : ''}
    <div id="tyreHint" class="res"></div>
    <div class="wheelgrid">${axles.map(a => `
      <div class="wcard" data-axle="${a}">
        <h3><span>${axleName(a)}</span><span class="live-mini" data-mini-axle="${a}"></span></h3>
        <div class="pair">
          <label class="f">${t('Между метками спереди, мм')}${input('data-a="front_mm"', f.axles[a].front_mm)}</label>
          <label class="f">${t('Между метками сзади, мм')}${input('data-a="rear_mm"', f.axles[a].rear_mm)}</label>
        </div>
        <div class="res small" data-res="${a}"></div>
      </div>`).join('')}</div>
    <p class="muted small">${t('Мешает двигатель или поддон — снесите метки на пол отвесом или угольником и меряйте по полу.')}</p>
  </div>`;
}

function bindTape(body, again) {
  const f = load();
  const resend = () => { for (const a of AXLES) if (any(f.axles[a], TAPE)) sendAxle(a); };
  const show = showTape = () => {
    const hint = $('#tyreHint', body);
    const size = notes().tyre || '';
    const tyre = parseTyre(size);
    if (tapeAt() === 'rim') hint.innerHTML = '';
    else if (!size.trim()) hint.innerHTML = `<div class="warn">${t('Впишите размер шины: без него миллиметры не перевести в градусы — чем больше колесо, тем меньше угол при той же разнице.')}</div>`;
    else if (!tyre) hint.innerHTML = `<div class="danger-box">${t('Не понял размер. Напишите как на боковине — например 175/70 R13 — или измеренный диаметр колеса в миллиметрах.')}</div>`;
    else if (tyre.rim && rimIn() && tyre.rim !== rimIn()) {
      hint.innerHTML = `<div class="warn">${t('У этой шины обод {a}″, а на шаге «Автомобиль» указан {b}″.', { a: tyre.rim, b: rimIn() })} <button class="btn small" id="fixRim">${t('Исправить на {a}″', { a: tyre.rim })}</button></div>`;
      $('#fixRim', hint).onclick = async () => { if (await setRim(tyre.rim)) $('#tyreSize', body).focus({ preventScroll: true }); };
    } else hint.innerHTML = `<p class="muted small">${t('Диаметр колеса ≈ {d} мм. На экране регулировки миллиметры — как на ободе, поэтому число там меньше, а угол тот же.', { d: Math.round(tyre.d) })}</p>`;
    for (const a of AXLES) {
      const el = $(`[data-res="${a}"]`, body);
      if (!el) continue;
      const { front_mm: A, rear_mm: B, off } = f.axles[a];
      const d = given(A) && given(B) ? Math.round((B - A) * 10) / 10 : null;
      el.innerHTML = (d === null ? '' : d > 0 ? t('Сзади на {d} мм больше — схождение (+).', { d })
        : d < 0 ? t('Спереди на {d} мм больше — расхождение (−).', { d: -d }) : t('Спереди и сзади поровну — схождение ноль.')) +
        (off && d !== null ? `<p class="idle">${t('Схождение на экране — со струн.')} <button class="linklike" data-use-tape="${a}">${t('Взять эти числа')}</button></p>` : '');
      const use = $('[data-use-tape]', el);
      if (use) use.onclick = () => { useTape(a); show(); };
    }
  };
  $$('[data-at]', body).forEach(b => b.onclick = () => {
    saveNote('tape_at', b.dataset.at === 'rim' ? 'rim' : '');
    resend();
    again(`[data-at="${b.dataset.at}"]`);
  });
  const size = $('#tyreSize', body);
  if (size) {
    size.oninput = () => { saveNote('tyre', size.value); resend(); show(); };
    // На шине написан и обод: не знали его — теперь знаем.
    size.onchange = () => { const tyre = parseTyre(size.value); if (tyre && tyre.rim && !rimIn()) setRim(tyre.rim); };
  }
  $$('.wcard[data-axle]', body).forEach(card => {
    const a = card.dataset.axle;
    $$('input', card).forEach(inp => {
      inp.addEventListener('input', () => {
        f.axles[a][inp.dataset.a] = num(inp.value);
        // Рулетку стёрли — снова считаются струны, если они введены.
        if (any(f.axles[a], TAPE)) useTape(a); else { useStrings(a); sendAxle(a); }
        show();
      });
      inp.addEventListener('change', () => sendNow('axle-' + a));
    });
  });
}

// ── Струны: стоят ли они параллельно машине ──────────────────────────

function stringBox(ss, scope) {
  return `<details class="panel" id="boxCheck"${scope === 'rear' ? '' : ' open'}>
    <summary>${t('Проверка установки струн')} <span class="muted">${t('— самая частая причина ошибки')}</span></summary>
    <p class="muted small">${t('Совет «сделайте отступы спереди и сзади одинаковыми» верен только при равных колеях. Введите расстояние от струны до центра ступицы на каждом колесе — программа скажет, как сдвинуть концы струн.')}
      ${t('Колеи — на шаге «Автомобиль» (сейчас: перед {f} мм, зад {r} мм).', { f: ss.track_front_mm || '—', r: ss.track_rear_mm || '—' })}</p>
    <div class="cols4">
      <label class="f">${t('Левая, у переднего')}${input('data-box="lf"', null)}</label>
      <label class="f">${t('Левая, у заднего')}${input('data-box="lr"', null)}</label>
      <label class="f">${t('Правая, у переднего')}${input('data-box="rf"', null)}</label>
      <label class="f">${t('Правая, у заднего')}${input('data-box="rr"', null)}</label>
    </div>
    <div id="boxHint" class="res"></div>
  </details>`;
}

function bindStringBox(body) {
  const box = { ...((state.session && state.session.box) || {}) };
  $$('[data-box]', body).forEach(inp => {
    inp.value = box[inp.dataset.box] ?? '';
    inp.oninput = () => { box[inp.dataset.box] = inp.value; saveJob({ box: { ...box } }); boxCheck(body); };
  });
  boxCheck(body);
}

function boxCheck(body) {
  const ss = state.session || {};
  const [lf, lr, rf, rr] = ['lf', 'lr', 'rf', 'rr'].map(k => num($(`[data-box="${k}"]`, body).value));
  const hint = $('#boxHint', body);
  if ([lf, lr, rf, rr].some(v => v === null)) { hint.innerHTML = ''; return; }
  const tf = ss.track_front_mm, tr = ss.track_rear_mm;
  if (!tf || !tr) {
    hint.innerHTML = `<div class="warn">${t('Укажите колеи передней и задней оси на шаге «Автомобиль» — без них проверка невозможна.')}</div>`;
    return;
  }
  // Струна параллельна оси машины, когда отступ спереди минус отступ сзади
  // равен (колея зад − колея перед) / 2.
  const want = (tr - tf) / 2;
  const rows = [[t('Левая'), lf - lr], [t('Правая'), rf - rr]].map(([n, got]) => {
    const off = want - got;
    return Math.abs(off) <= 1
      ? `<div class="ok-box">✓ ${t('{side} струна параллельна оси автомобиля.', { side: n })}</div>`
      : `<div class="danger-box">✗ ${off > 0
          ? t('{side} струна: «перед − зад» = {got} мм, нужно {want} мм. Сдвиньте конец у переднего колеса на {off} мм дальше от колеса.', { side: n, got: got.toFixed(1), want: want.toFixed(1), off: Math.abs(off).toFixed(1) })
          : t('{side} струна: «перед − зад» = {got} мм, нужно {want} мм. Сдвиньте конец у переднего колеса на {off} мм ближе к колесу.', { side: n, got: got.toFixed(1), want: want.toFixed(1), off: Math.abs(off).toFixed(1) })}</div>`;
  });
  hint.innerHTML = rows.join('') + `<p class="muted small">${t('Требуемая разница {want} мм — из-за разных колей ({tf} и {tr} мм).', { want: want.toFixed(1), tf, tr })}</p>`;
}

// ── Ось поворота и соседние оси ──────────────────────────────────────

// Углы поворота колёс (toe-out on turns). Разница влево и вправо больше 1° —
// погнут поворотный рычаг кулака или рулевая тяга, даже если схождение в
// норме: так колёса и стирают шины в поворотах. Методика ASE.
function tootCheck(body) {
  const box = $('#tootRes', body);
  if (!box) return;
  const [l, r] = ['toot_l', 'toot_r'].map(k => deg($(`[data-note="${k}"]`, body).value));
  if (l === null || r === null) { box.innerHTML = ''; return; }
  const d = Math.abs(l - r);
  const odd = l < 20 || r < 20
    ? `<p class="muted small">${t('Внутреннее колесо повёрнуто меньше наружного — так бывает редко; проверьте замер и данные завода.')}</p>` : '';
  box.innerHTML = (d > 1
    ? `<div class="danger-box">✕ ${t('Разница {d}°: один из поворотных рычагов кулака или рулевая тяга погнуты. Сравните с данными завода и проверьте рычаги до регулировки схождения.', { d: d.toFixed(1) })}</div>`
    : `<div class="ok-box">✓ ${t('Влево и вправо почти одинаково ({l}° и {r}°): поворотные рычаги в порядке.', { l: l.toFixed(1), r: r.toFixed(1) })}</div>`) + odd;
}

// Параллельность соседних осей. Western Star (бюллетень 35-10) допускает
// разницу 1/8″ между сторонами, Mack (бюллетень 2022 года) — 1/8″ или 1/4″,
// смотря какая подвеска.
export function tandem(n) {
  const l = num(n.tandem_l), r = num(n.tandem_r), w = num(n.tandem_track);
  if (l === null || r === null) return null;
  const d = Math.round(Math.abs(l - r) * 10) / 10;
  const angle = w > 0 ? Math.atan(d / w) * 180 / Math.PI : null;
  return { l, r, d, angle, left: l > r, status: d <= 3.2 ? 'good' : d <= 6.4 ? 'marginal' : 'bad' };
}

function tandemCheck(body) {
  const box = $('#tandemRes', body);
  if (!box) return;
  const v = tandem({ tandem_l: $('[data-note="tandem_l"]', body).value, tandem_r: $('[data-note="tandem_r"]', body).value, tandem_track: $('[data-note="tandem_track"]', body).value });
  if (!v) { box.innerHTML = ''; return; }
  const angle = v.angle === null ? '' : ` ${t('Это перекос {a}.', { a: fmtDeg(v.angle).replace('+', '') })}`;
  const where = v.left ? t('Задняя из двух осей катится влево.') : t('Задняя из двух осей катится вправо.');
  box.innerHTML = v.status === 'good'
    ? `<div class="ok-box">✓ ${t('Оси параллельны: слева и справа разница {d} мм — не больше 3 мм (1/8″).', { d: v.d })}${angle}</div>`
    : v.status === 'marginal'
      ? `<div class="warn">${t('Разница {d} мм. Одни подвески допускают до 6 мм (1/4″), другие — не больше 3 мм (1/8″): посмотрите данные своей.', { d: v.d })}${angle} ${where}</div>`
      : `<div class="danger-box">✕ ${t('Разница {d} мм: ось стоит косо. Проверьте стремянки, реактивные тяги и их втулки, потом выставьте ось.', { d: v.d })}${angle} ${where}</div>`;
}
