// Шаг 5: протокол «до / после».

import { state, on, api, saveJob, toast, $, $$ } from '../state.js';
import { esc, fmtDM, fmtDeg, fmtMM, parseAngle, statusText } from '../fmt.js';
import { t, lang } from '../i18n.js';
import { go, snapshot, startNewCar } from '../app.js';
import { prefs } from '../prefs.js';
import { GLYPH } from '../widgets.js';
import { figure } from '../illus.js';
import { tandem } from './manual.js';

let root, data = null, version = '';

// Госномер, пробег и исполнитель — часть работы: у следующей машины они свои.
const meta = () => (state.session && state.session.report_meta) || {};

export function mount(el) {
  root = el;
  on('session', () => { if (state.screen === 'report') load(); });
}

export function show() { load(); }

async function load() {
  try { data = await api('/api/report'); } catch (e) { toast(e.message, true); return; }
  if (!version) { try { version = (await api('/api/about')).version; } catch { /* без версии */ } }
  render();
}

const notes = () => (state.session && state.session.notes) || {};
function setNote(k, v) { saveJob({ notes: { ...notes(), [k]: v } }); }

// Контрольная поездка по бюллетеню Hyundai 20-SS-001H: прямая ровная дорога
// без ветра, 64 км/ч (40 миль/ч), руль отпущен; машина уходит на метр — по
// ширине полосы — дольше чем за 6 с: норма. Повторить в обратную сторону.
function roadVerdict() {
  const n = notes();
  if (n.road_pull === 'none') return 'good';
  // Секунды — как написали: «7», «7,5», «7 с».
  if (n.road_pull === 'left' || n.road_pull === 'right') return parseFloat(String(n.road_secs || '').replace(',', '.')) > 6 ? 'good' : 'bad';
  return '';
}

const roadText = v => (v === 'good' ? t('Контрольная поездка: машина держит прямую.')
  : v === 'bad' ? t('Контрольная поездка: машину уводит. Проверьте давление, перестановку шин местами, тормоза, затем развал и кастер по бортам.') : '');

// Руль стоит криво, хотя машина держит прямую, — схождение поделено между
// колёсами неровно. Сумму не трогают: сколько убрали слева, столько справа.
const wheelText = () => ({
  left: t('Руль повёрнут влево: убавьте схождение левому переднему колесу и на столько же прибавьте правому. Сумма не изменится, а руль встанет ровно.'),
  right: t('Руль повёрнут вправо: убавьте схождение правому переднему колесу и на столько же прибавьте левому. Сумма не изменится, а руль встанет ровно.'),
}[notes().road_wheel] || '');

const BOX = { good: 'ok-box', marginal: 'warn', bad: 'danger-box' };
const resultBox = (st, text) => `<div class="${BOX[st]}">${GLYPH[st]} ${text}</div>`;

function roadResult() {
  const v = roadVerdict(), wheel = wheelText();
  return (v ? resultBox(v, roadText(v)) : '') + (wheel ? `<div class="note">${wheel}</div>` : '');
}

// Не проверяли — на бумаге этому блоку делать нечего.
const roadDone = () => ['road_pull', 'road_wheel', 'road_secs'].some(k => notes()[k]);

// Машинам с ESP и электроусилителем после регулировки калибруют датчик угла
// поворота руля (тот же бюллетень). Хозяину «Волги» эта строка ни к чему.
function sensorNote() {
  const v = (state.session && state.session.vehicle) || {};
  if (v.year_from && v.year_from < 2000) return '';
  return `<p class="muted no-print" style="font-size:13px;margin-top:10px">${t('Машине с ESP или электроусилителем руля после регулировки схождения калибруют датчик угла поворота руля — обычно сканером. Загорелась лампа — начните с этого.')}</p>`;
}

function roadPanel() {
  const n = notes();
  const sel = (k, opts) => `<select data-note="${k}">${opts.map(([v, label]) => `<option value="${v}"${(n[k] || '') === v ? ' selected' : ''}>${esc(label)}</option>`).join('')}</select>`;
  return `<div class="panel${roadDone() ? '' : ' no-print'}" id="roadPanel" style="margin-top:14px">
    <div class="row" style="align-items:flex-start;gap:18px">
      <div class="grow" style="min-width:300px">
        <h2 style="margin-top:0">${t('Контрольная поездка')}</h2>
        <p class="muted no-print" style="font-size:13px">${t('Ровная прямая дорога без ветра, около 64 км/ч, руль отпущен, удержание в полосе выключено. Заметьте, за сколько секунд машину уведёт на метр, и повторите в обратную сторону — так видно, дорога это или машина.')}</p>
        <div class="cols3">
          <label class="f">${t('Увод')}${sel('road_pull', [['', t('не проверяли')], ['none', t('держит прямую')], ['left', t('влево')], ['right', t('вправо')]])}</label>
          <label class="f">${t('Секунд на 1 м')}<input type="text" inputmode="decimal" data-note="road_secs" value="${esc(n.road_secs || '')}" placeholder="${esc(t('если уводит'))}"></label>
          <label class="f">${t('Руль при езде прямо')}${sel('road_wheel', [['', t('не проверяли')], ['straight', t('ровно')], ['left', t('повёрнут влево')], ['right', t('повёрнут вправо')]])}</label>
        </div>
        <div class="res" id="roadRes" aria-live="polite">${roadResult()}</div>
        ${sensorNote()}
      </div>
      <div class="no-print" style="flex:0 1 320px">${figure('roadTest')}</div>
    </div></div>`;
}

// Что ещё проверили на шаге «Замер», [итог, строка]: углы поворота колёс и
// параллельность соседних осей грузовика или прицепа.
function extras() {
  const n = notes(), out = [];
  const l = parseAngle(n.toot_l), r = parseAngle(n.toot_r);
  if (Number.isFinite(l) && Number.isFinite(r)) {
    const d = Math.abs(l - r);
    out.push([d > 1 ? 'bad' : 'good', t('Углы поворота (наружное колесо на 20°): внутреннее влево {l}°, вправо {r}°, разница {d}°.', { l: l.toFixed(1), r: r.toFixed(1), d: d.toFixed(1) })]);
  }
  const v = tandem(n);
  if (v) {
    const angle = v.angle === null ? '' : ` (${fmtDeg(v.angle).replace('+', '')})`;
    out.push([v.status, t('Соседние оси: слева {l} мм, справа {r} мм, разница {d} мм{angle}.', { l: v.l, r: v.r, d: v.d, angle })]);
  }
  return out;
}

// Оговорки к замеру: что измерено грубо, чего не хватает.
const warningsOf = sn => (sn ? [...new Set([...(sn.result.warnings || []),
  ...Object.values(sn.result.wheels).flatMap(w => (w.quality && w.quality.Warnings) || [])])] : []);

const AXLES = () => ({ front: t('Передняя ось'), rear: t('Задняя ось'), vehicle: t('Автомобиль в целом') });

function cell(p, isToe) {
  if (!p) return '<td class="v dim">—</td>';
  const mm = isToe && p.measured_mm !== undefined && p.measured_mm !== null ? `<span class="mm">${fmtMM(p.measured_mm)}</span>` : '';
  // Знак рядом с цветом: протокол печатают и на чёрно-белом принтере.
  const g = GLYPH[p.status] ? `<span class="glyph" aria-hidden="true">${GLYPH[p.status]}</span>` : '';
  return `<td class="v ${p.status === 'no_spec' ? '' : p.status}">${fmtDM(p.measured)}${g}${mm}</td>`;
}

// Строки обоих снимков: угол, измеренный только в одном из них, — тоже
// строка. Порядок — как в протоколе с сервера.
function rowsOf(before, after) {
  const out = [...(after || before).report.params];
  let at = 0;
  for (const p of (after && before ? before.report.params : [])) {
    const i = out.findIndex(x => x.key === p.key);
    if (i >= 0) at = i + 1; else out.splice(at++, 0, p);
  }
  return out;
}

const byKey = sn => Object.fromEntries((sn ? sn.report.params : []).map(p => [p.key, p]));

function table(before, after) {
  const bmap = byKey(before), amap = byKey(after);
  const all = rowsOf(before, after);
  const cols = 3 + !!before + !!after;
  let rows = '';
  for (const [axle, name] of Object.entries(AXLES())) {
    const ps = all.filter(p => p.axle === axle);
    if (!ps.length) continue;
    rows += `<tr class="axle"><td colspan="${cols}">${name}</td></tr>`;
    for (const { key } of ps) {
      const isToe = key.includes('toe');
      const p = amap[key] || bmap[key];
      const mm = p.spec_mm ? `<span class="mm">${fmtMM(p.spec_mm.min)} … ${fmtMM(p.spec_mm.max)}</span>` : '';
      const spec = p.spec ? `${fmtDM(p.spec.min)} … ${fmtDM(p.spec.max)}${mm}` : `<span class="dim">${t('нет данных')}</span>`;
      const only = after && !amap[key] ? `<span class="more">${t('после регулировки не измерено')}</span>` : '';
      rows += `<tr><td>${esc(p.label)}</td>
        ${before ? cell(bmap[key], isToe) : ''}${after ? cell(amap[key], isToe) : ''}
        <td class="spec">${spec}</td><td>${esc(statusText(p.status))}${only}${p.advice ? `<span class="more">${esc(p.advice)}</span>` : ''}</td></tr>`;
    }
  }
  return `<table class="params rep"><thead><tr><th>${t('Параметр')}</th>${before ? `<th>${t('До')}</th>` : ''}${after ? `<th>${t('После')}</th>` : ''}<th>${t('Допуск')}</th><th>${t('Итог')}</th></tr></thead><tbody>${rows}</tbody></table>`;
}

const whenText = d => d.toLocaleString(lang === 'en' ? 'en-GB' : 'ru-RU');
const carName = v => (v && v.source_kind !== 'class_guidance' ? v.title : t('не указан'));
const scopeName = s => (s === 'front' ? t('только передняя ось') : t('только задняя ось'));

// Протокол одним сообщением — отправить клиенту в мессенджере или сохранить
// в заметках.
function asText() {
  const { before, after, session: ss } = data;
  const last = after || before, m = meta();
  const bmap = byKey(before), amap = byKey(after);
  const lines = [
    prefs.workshop && prefs.workshop.name,
    `${t('Сход-развал')}: ${carName(ss.vehicle)}`,
    [whenText(new Date(last.time)), m.plate, m.odo && t('{n} км', { n: m.odo }), ss.scope && scopeName(ss.scope)].filter(Boolean).join(' · '),
    last.demo && t('Учебная машина: это демонстрация, а не замер.'),
  ].filter(Boolean);
  const all = rowsOf(before, after);
  for (const [axle, name] of Object.entries(AXLES())) {
    const ps = all.filter(p => p.axle === axle);
    if (ps.length) lines.push('', name);
    for (const { key } of ps) {
      const p = amap[key] || bmap[key];
      const vals = [bmap[key], amap[key]].filter(Boolean).map(x => fmtDM(x.measured)).join(' → ');
      lines.push(`${GLYPH[p.status] || '·'} ${p.label}: ${vals}${p.spec ? ` (${t('норма {range}', { range: `${fmtDM(p.spec.min)} … ${fmtDM(p.spec.max)}` })})` : ''}`);
    }
  }
  const road = roadVerdict(), more = [...extras(), ...(road ? [[road, roadText(road)]] : [])];
  if (more.length) lines.push('', ...more.map(([st, text]) => `${GLYPH[st]} ${text}`));
  // Без оговорок грубый замер в сообщении выглядел бы точным.
  const warnings = warningsOf(last);
  if (warnings.length) lines.push('', `${t('На что обратить внимание')}:`, ...warnings.map(w => `— ${w}`));
  return lines.join('\n');
}

async function copyText(text) {
  try { await navigator.clipboard.writeText(text); return; } catch { /* окно без доступа к буферу — старым способом */ }
  const a = document.createElement('textarea');
  a.value = text;
  a.style.cssText = 'position:fixed;opacity:0';
  document.body.append(a);
  a.select();
  const ok = document.execCommand('copy');
  a.remove();
  if (!ok) throw new Error(t('Не получилось скопировать'));
}

function render() {
  if (!root || !data) return;
  const ss = data.session;
  const v = ss.vehicle;
  const lim = ss.limits;
  const before = data.before, after = data.after;
  const last = after || before;
  const when = last ? new Date(last.time) : new Date();

  let verdict = '';
  if (last) {
    const st = last.report.overall_status;
    const txt = {
      good: t('Все углы в допуске'), marginal: t('Углы в допуске, но у границы'),
      bad: t('Вне допуска: {n}', { n: last.report.out_of_spec }), no_spec: t('Допуски не заданы'),
    }[st];
    verdict = `<div class="${st === 'good' ? 'ok-box' : st === 'bad' ? 'danger-box' : 'note'}" style="font-size:16px;font-weight:600">${txt} — ${after ? t('после регулировки') : t('до регулировки')}</div>`;
  }

  const warnings = warningsOf(last);
  const steps = before && before.report.steps ? before.report.steps : [];
  const limName = lim ? (lim.source_kind === 'class_guidance' ? t('ориентир по классу: {model}', { model: lim.model }) : lim.title) : '';

  root.innerHTML = `
    <div style="max-width:1080px">
      <div class="report-head">
        <div>
          <h1>${t('Протокол сход-развала')}</h1>
          ${version ? `<p class="dim" style="font-size:12px;margin:0">${esc(t('«Сход-развал — открытый стенд», версия {v}', { v: version }))}</p>` : ''}
        </div>
        ${prefs.workshop && prefs.workshop.name ? `<div class="ws" style="text-align:right"><b>${esc(prefs.workshop.name)}</b><span>${esc(prefs.workshop.contacts || '')}</span></div>` : ''}
      </div>
      <div class="row no-print" style="justify-content:flex-end;align-items:center;margin:8px 0 12px">
        <div class="actions" style="margin:0">
          <button class="btn" id="rBefore">${before ? t('Переснять «до»') : t('Снимок «до»')}</button>
          <button class="btn" id="rAfter">${after ? t('Переснять «после»') : t('Снимок «после»')}</button>
          ${last ? `<button class="btn" id="rCopy" title="${esc(t('Для мессенджера или заметок'))}">${t('Скопировать текстом')}</button>` : ''}
          <button class="btn primary" id="rPrint" ${last ? '' : 'disabled'}>${t('Печать / PDF')}</button>
          <button class="btn" id="rNew" title="${esc(t('Эта машина останется в журнале'))}">${t('Новый автомобиль')}</button>
        </div>
      </div>
      <div class="panel">
        <div class="kv">
          <div>${t('Дата')}</div><div>${whenText(when)}</div>
          <div>${t('Автомобиль')}</div><div>${esc(carName(v))}</div>
          ${ss.scope ? `<div>${t('Измерена')}</div><div>${scopeName(ss.scope)}</div>` : ''}
          <div>${t('Госномер / VIN')}</div><div><input type="text" data-meta="plate" maxlength="60" value="${esc(meta().plate || '')}" style="width:100%;max-width:360px" aria-label="${esc(t('Госномер / VIN'))}"></div>
          <div>${t('Пробег, км')}</div><div><input type="text" data-meta="odo" maxlength="20" value="${esc(meta().odo || '')}" style="width:100%;max-width:200px" aria-label="${esc(t('Пробег, км'))}"></div>
          <div>${t('Выполнил')}</div><div><input type="text" data-meta="who" maxlength="100" value="${esc(meta().who || (prefs.workshop && prefs.workshop.who) || '')}" style="width:100%;max-width:360px" aria-label="${esc(t('Выполнил'))}"></div>
          <div>${t('Подвеска')}</div><div>${esc(t('перед: {front}; зад: {rear}', { front: ss.front_suspension.name, rear: ss.rear_suspension.name }))}</div>
          <div>${t('Допуски')}</div><div>${lim ? `${esc(limName)} <span class="badge ${esc(lim.source_kind)}">${esc(lim.source_label)}</span>` : t('не заданы')}</div>
          ${ss.rim_diameter_in ? `<div>${t('Обод')}</div><div>${t('{rim}″ — к этому диаметру отнесено схождение в мм', { rim: ss.rim_diameter_in })}</div>` : ''}
        </div>
        ${lim && lim.disclaimer ? `<div class="warn">${esc(lim.disclaimer)}</div>` : ''}
        ${lim && lim.source_reference && lim.source_kind !== 'class_guidance' ? `<p class="muted" style="margin-top:8px;font-size:12.5px"><b>${t('Источник:')}</b> ${esc(lim.source_reference)}</p>` : ''}
        ${ss.conditions ? `<p class="muted" style="margin-top:10px"><b>${t('Условия замера:')}</b> ${esc(ss.conditions)}</p>` : ''}
      </div>
      ${!last ? `<div class="panel" style="margin-top:14px">
        <h2 style="margin-top:0">${t('Снимков пока нет')}</h2>
        <p class="muted">${t('Протокол строится из двух снимков: «до» — перед регулировкой, «после» — когда всё выставлено. В снимок попадает всё, что сейчас измерено, — хоть одно колесо. Клавиша F5 на экране регулировки делает снимок в один нажим.')}</p>
        <div class="actions"><button class="btn primary" id="rGoLive">${t('К экрану регулировки')}</button></div></div>` : `
      ${last.demo ? `<div class="warn" style="margin-top:14px"><b>${t('Учебная машина: это демонстрация, а не замер.')}</b></div>` : ''}
      <div style="margin-top:14px">${verdict}</div>
      <div class="panel" style="margin-top:14px">${table(before, after)}</div>
      ${warnings.length ? `<div class="panel"><h2 style="margin-top:0">${t('На что обратить внимание')}</h2><ul class="plain">${warnings.map(w => `<li>${esc(w)}</li>`).join('')}</ul></div>` : ''}
      ${steps.length ? `<div class="panel${after ? ' no-print' : ''}"><h2 style="margin-top:0">${t('Порядок регулировки (по замеру «до»)')}</h2><ol class="steps">
        ${steps.map(s => `<li><b>${esc(s.title)}</b><div>${esc(s.detail)}</div>${s.why ? `<div class="why">${esc(s.why)}</div>` : ''}</li>`).join('')}</ol></div>` : ''}
      ${extras().length ? `<div class="res">${extras().map(([st, text]) => resultBox(st, text)).join('')}</div>` : ''}`}
      ${roadPanel()}
      <p class="muted" style="font-size:12px;margin-top:14px">${t('Протокол сформирован программой «Сход-развал — открытый стенд» (свободная программа, AGPL-3.0). Программа считает то, что измерено; она не проверяет давление в шинах, люфты и ровность площадки.')}</p>
    </div>`;

  $$('[data-meta]', root).forEach(inp => inp.oninput = () => {
    saveJob({ report: { ...meta(), [inp.dataset.meta]: inp.value } });
  });
  $('#rNew', root).onclick = () => startNewCar();
  // Меняется только итог: перерисовать всё — значит отобрать фокус у того, кто
  // выбирает с клавиатуры. Секунды — когда поле оставили, а не на каждой цифре.
  $$('[data-note]', root).forEach(el => {
    el.addEventListener('input', () => setNote(el.dataset.note, el.value));
    el.addEventListener('change', () => {
      setNote(el.dataset.note, el.value);
      $('#roadRes', root).innerHTML = roadResult();
      $('#roadPanel', root).classList.toggle('no-print', !roadDone());
    });
  });
  $('#rBefore', root).onclick = async () => { await snapshot('before'); load(); };
  $('#rAfter', root).onclick = async () => { await snapshot('after'); load(); };
  $('#rPrint', root).onclick = () => window.print();
  const copy = $('#rCopy', root);
  if (copy) copy.onclick = () => copyText(asText()).then(() => toast(t('Протокол скопирован — вставьте его в сообщение.'))).catch(e => toast(e.message, true));
  const gl = $('#rGoLive', root);
  if (gl) gl.onclick = () => go('live');
}
