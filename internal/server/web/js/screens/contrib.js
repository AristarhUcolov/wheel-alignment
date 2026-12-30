// Внести допуски из руководства: проверка, сохранение у себя, файл для проекта.

import { state, api, toast, updateSession, h, $, $$ } from '../state.js';
import { esc, fmtDM, parseNum, parseAngle } from '../fmt.js';
import { t } from '../i18n.js';
import { go } from '../app.js';
import { parseRim } from '../rim.js';

let root, susp = null;

// Своя запись, которую правят. Чего в форме нет — номинал не посередине,
// условия, ссылка, — при правке не пропадает, и цифра, которую не трогали,
// остаётся той же, а не пересчитанной из показанных минут.
let own = null;

// Машина, для которой открыта форма, и правили ли её. Пока правят, на стенде
// могут выбрать другую — набранное всё равно относится к этой.
let subject = null, dirty = false;

const AX = () => [
  { k: 'camber', n: t('Развал'), hint: t('«+» — верх колеса наружу'), axles: ['front', 'rear'] },
  { k: 'caster', n: t('Кастер (продольный наклон оси/шкворня)'), hint: t('«+» — верх оси назад'), axles: ['front'] },
  { k: 'sai', n: t('Поперечный наклон оси/шкворня'), hint: t('обычно 5–15°'), axles: ['front'] },
  { k: 'total_toe', n: t('Суммарное схождение, в градусах'), hint: t('«+» — колёса сходятся спереди'), axles: ['front', 'rear'] },
];

export function mount(el) {
  root = el;
  for (const ev of ['input', 'change']) root.addEventListener(ev, () => { dirty = true; });
}

// Заглянули в инструкцию проверить знак и вернулись — набранное на месте.
export async function show() {
  if (dirty) { renderKept(); return; }
  await open();
}

async function open() {
  const v = (state.session || {}).vehicle || null;
  try {
    if (!susp) susp = await api('/api/suspensions');
    own = v && v.local ? (await api('/api/specs/' + encodeURIComponent(v.id))).spec : null;
  } catch (e) { toast(e.message, true); return; }
  subject = v;
  dirty = false;
  render();
}

function renderKept() {
  const box = $('#cKept', root);
  box.innerHTML = `<div class="note" style="margin-bottom:16px;display:flex;gap:12px;align-items:center;flex-wrap:wrap"><span style="flex:1 1 260px">${t('Здесь то, что вы уже набрали. Не нужно — начните с чистой формы.')}</span><button class="btn small" id="cFresh">${t('Чистая форма')}</button></div>`;
  $('#cFresh', box).onclick = async () => { await open(); $('#cMake', root).focus(); };
}

function sel(id, list, cur) {
  return `<select id="${id}"><option value="">${t('не указано')}</option>${list.filter(s => s.id).map(s => `<option value="${esc(s.id)}"${s.id === cur ? ' selected' : ''}>${esc(s.name)}</option>`).join('')}</select>`;
}

function render() {
  const ss = state.session || {};
  const v = subject && subject.source_kind !== 'class_guidance' ? subject : null;
  const pre = {
    make: v ? v.make : '', model: v ? v.model : '', cls: v ? v.class : '',
    front: ss.front_suspension ? ss.front_suspension.id : '', rear: ss.rear_suspension ? ss.rear_suspension.id : '',
    rim: ss.rim_diameter_in || '',
    from: v && v.year_from ? v.year_from : '', to: v && v.year_to ? v.year_to : '',
  };
  // Схождение, записанное в миллиметрах, правится в миллиметрах: градусы из
  // него посчитаны программой, и сохранять их вместо исходных цифр — значит
  // потерять, как было в документе.
  const mmRange = ax => own && own[ax + '_total_toe_mm'] ? own[ax + '_total_toe_mm'] : null;
  const range = (ax, k) => own && own[ax] && own[ax][k] && !(k === 'total_toe' && mmRange(ax)) ? own[ax][k] : null;
  const val = r => r === null || r === undefined ? '' : fmtDM(r, { sign: true }).replace('′', "'");
  const mmVal = (ax, b) => { const r = mmRange(ax); return r ? String(r[b]) : ''; };
  const ownSrc = (own && own.source) || {};
  const ownCond = (own && own.conditions) || {};
  const kind = ownSrc.kind && ownSrc.kind !== 'class_guidance' && ownSrc.kind !== 'catalog' ? ownSrc.kind : 'unverified';
  const axes = AX();
  const classes = [['', t('не указан')], ['car', t('Легковой')], ['suv', t('Внедорожник')], ['lcv', t('Фургон, LCV')], ['truck', t('Грузовой')], ['bus', t('Автобус')]];

  root.innerHTML = `
    <div style="max-width:1080px">
      <h1>${t('Внести допуски из руководства')}</h1>
      <div class="warn" style="margin:10px 0 16px"><b>${t('Вносите только то, что видите в документе.')}</b> ${t('Выдуманный угол развала — это не опечатка, а съеденная за сезон резина. Пустое поле лучше выдуманного: программа честно покажет «нет данных».')}</div>
      <div id="cKept"></div>

      <div class="panel">
        <h3 style="margin-top:0">${t('Автомобиль')}</h3>
        <div class="cols3">
          <label class="f">${t('Марка')}<input type="text" id="cMake" value="${esc(pre.make)}" placeholder="${esc(t('ГАЗ'))}"></label>
          <label class="f">${t('Модель')}<input type="text" id="cModel" value="${esc(pre.model)}" placeholder="${esc(t('3110 «Волга»'))}"></label>
          <label class="f">${t('Модификация')}<input type="text" id="cTrim" placeholder="${esc(t('необязательно'))}" value="${esc((own && own.trim) || '')}"></label>
          <label class="f">${t('Год начала выпуска')}<input type="text" inputmode="numeric" data-num id="cFrom" placeholder="1997" value="${pre.from}"></label>
          <label class="f">${t('Год окончания')}<input type="text" inputmode="numeric" data-num id="cTo" placeholder="${esc(t('пусто — выпускается'))}" value="${pre.to}"></label>
          <label class="f">${t('Класс')}<select id="cClass">
            ${classes.map(([k, n]) => `<option value="${k}"${k === pre.cls ? ' selected' : ''}>${n}</option>`).join('')}</select></label>
          <label class="f">${t('Передняя подвеска')}${sel('cFront', susp.front, pre.front)}</label>
          <label class="f">${t('Задняя подвеска')}${sel('cRear', susp.rear, pre.rear)}</label>
          <label class="f">${t('Диаметр обода, дюймы')}<input type="text" id="cRim" placeholder="205/65 R15" autocomplete="off" value="${pre.rim}">
            <small>${t('Обязателен, если схождение в миллиметрах: «3 мм» на 13″ и на 17″ — разные углы.')}</small></label>
        </div>
      </div>

      <div class="panel">
        <h3 style="margin-top:0">${t('Углы')}</h3>
        <p class="muted" style="font-size:13px">${t('Вводите как в руководстве: 0°30\', -0 30 или десятичными градусами 0.5. Справа от поля видно, как программа поняла число.')}</p>
        ${['front', 'rear'].map(ax => `
          <h3>${ax === 'front' ? t('Передняя ось') : t('Задняя ось')}</h3>
          <div class="cols2">
            ${axes.filter(a => a.axles.includes(ax)).map(a => `
              <label class="f">${a.n} <small>${a.hint}</small>
                <span class="row" style="gap:6px;align-items:center">
                  <input type="text" data-ax="${ax}" data-k="${a.k}" data-b="min" placeholder="${esc(t('от'))}" style="width:110px" value="${val(range(ax, a.k) && range(ax, a.k).min)}">
                  <input type="text" data-ax="${ax}" data-k="${a.k}" data-b="max" placeholder="${esc(t('до'))}" style="width:110px" value="${val(range(ax, a.k) && range(ax, a.k).max)}">
                  <span class="dim num" data-show="${ax}-${a.k}"></span>
                </span></label>`).join('')}
            <label class="f">${t('Суммарное схождение в мм, если в документе так')}
              <span class="row" style="gap:6px"><input type="text" inputmode="decimal" data-num data-mm="${ax}" data-b="min" placeholder="${esc(t('от, мм'))}" style="width:110px" value="${esc(mmVal(ax, 'min'))}">
              <input type="text" inputmode="decimal" data-num data-mm="${ax}" data-b="max" placeholder="${esc(t('до, мм'))}" style="width:110px" value="${esc(mmVal(ax, 'max'))}"></span></label>
          </div>
          <div class="cols3" style="margin-top:8px">
            ${['camber', ...(ax === 'front' ? ['caster'] : []), 'toe'].map(k => `
              <label class="chk"><input type="checkbox" data-adj="${ax}-${k}"><span>${{ camber: t('Развал регулируется'), caster: t('Кастер регулируется'), toe: t('Схождение регулируется') }[k]}</span></label>`).join('')}
          </div>
          <label class="f" style="margin-top:6px">${t('Чем регулируется (по руководству)')}<input type="text" data-method="${ax}" placeholder="${esc(t('например: регулировочные шайбы под осью нижнего рычага'))}"></label>`).join('')}
        <div class="cols3" style="margin-top:12px">
          <label class="f">${t('Разница развала лев./прав. не более')}<input type="text" id="cXCam" placeholder="0°30'" value="${esc(val(own && own.front && own.front.max_cross_camber))}"></label>
          <label class="f">${t('Разница кастера лев./прав. не более')}<input type="text" id="cXCas" placeholder="0°30'" value="${esc(val(own && own.front && own.front.max_cross_caster))}"></label>
          <label class="f">${t('Угол тяги не более')}<input type="text" id="cThr" placeholder="0°15'" value="${esc(val(own && own.max_thrust_angle))}"></label>
        </div>
      </div>

      <div class="panel">
        <h3 style="margin-top:0">${t('Условия замера и источник')}</h3>
        <div class="cols3">
          <label class="f">${t('Загрузка')}<input type="text" id="cLoad" placeholder="${esc(t('снаряжённая масса, полный бак'))}" value="${esc(ownCond.load || '')}"></label>
          <label class="f">${t('Давление в шинах')}<input type="text" id="cPress" placeholder="${esc(t('по норме, одинаково по бортам'))}" value="${esc(ownCond.pressure || '')}"></label>
          <label class="f">${t('Осадка подвески')}<input type="text" id="cSettle" placeholder="${esc(t('прокатить 3–5 м вперёд'))}" value="${esc(ownCond.settle || '')}"></label>
          <label class="f">${t('Источник')}<select id="cKind">
            ${[['factory', t('Заводское руководство')], ['licensed', t('Лицензионная база')], ['community', t('Сообщество, перепроверено')], ['unverified', t('Не проверено')]]
              .map(([k, n]) => `<option value="${k}"${k === kind ? ' selected' : ''}>${n}</option>`).join('')}</select></label>
          <label class="f">${t('Документ, издание, страница')}<input type="text" id="cRef" placeholder="${esc(t('Руководство по ремонту ГАЗ-3110, стр. 112'))}" value="${esc(ownSrc.reference || '')}">
            <small>${t('Для заводского источника обязательно.')}</small></label>
          <label class="f">${t('Как вас указать')}<input type="text" id="cWho" placeholder="${esc(t('необязательно'))}" value="${esc(ownSrc.contributor || '')}"></label>
        </div>
        <label class="f" style="margin-top:10px">${t('Примечания')}<input type="text" id="cNotes" placeholder="${esc(t('особенности конструкции, порядок регулировки'))}" value="${esc((own && own.notes) || '')}"></label>
      </div>

      <div class="actions">
        <button class="btn primary" id="cCheck">${t('Проверить')}</button>
        <button class="btn good" id="cSave">${t('Сохранить у себя и выбрать')}</button>
        <a class="btn hidden" id="cFile" download="vehicle.json">${t('Скачать файл для проекта')}</a>
      </div>
      <div id="cOut" style="margin-top:14px"></div>
    </div>`;

  $$('[data-k]', root).forEach(inp => inp.addEventListener('input', () => showParsed(inp.dataset.ax, inp.dataset.k)));
  axes.forEach(a => a.axles.forEach(ax => showParsed(ax, a.k)));
  if (own) {
    for (const ax of ['front', 'rear']) {
      const a = own[ax].adjustable || {};
      for (const k of ['camber', 'caster', 'toe']) { const c = $(`[data-adj="${ax}-${k}"]`, root); if (c) c.checked = !!a[k]; }
      $(`[data-method="${ax}"]`, root).value = a.toe_method || a.camber_method || '';
    }
  }
  // Что стояло в поле с самого начала: по этому видно, что человек изменил.
  $$('input[type=text]', root).forEach(i => { i.dataset.was = i.value; });
  $('#cCheck', root).onclick = () => check(false);
  $('#cSave', root).onclick = () => check(true);
}

function showParsed(ax, k) {
  const lo = parseAngle($(`[data-ax="${ax}"][data-k="${k}"][data-b="min"]`, root).value);
  const hi = parseAngle($(`[data-ax="${ax}"][data-k="${k}"][data-b="max"]`, root).value);
  const out = $(`[data-show="${ax}-${k}"]`, root);
  if (lo === null && hi === null) { out.textContent = ''; return; }
  if (Number.isNaN(lo) || Number.isNaN(hi)) { out.innerHTML = `<span class="no">${t('не понял число')}</span>`; return; }
  out.textContent = `= ${lo === null ? '?' : fmtDM(lo)} … ${hi === null ? '?' : fmtDM(hi)}`;
}

const touched = el => el.value.trim() !== (el.dataset.was || '').trim();

// Чего нельзя молча пропустить: поле с непонятным числом и диапазон, у
// которого заполнена одна граница. Пропавшая при сохранении цифра хуже отказа.
function problems() {
  const out = [];
  const pair = (name, lo, hi, parse) => {
    const a = parse(lo.value), b = parse(hi.value);
    const bad = Number.isNaN(a) || Number.isNaN(b);
    if (bad) out.push(t('{name}: не понял число.', { name }));
    else if ((a === null) !== (b === null)) out.push(t('{name}: заполните обе границы, «от» и «до», или ни одной.', { name }));
  };
  for (const ax of ['front', 'rear']) {
    const axle = ax === 'front' ? t('Передняя ось') : t('Задняя ось');
    for (const a of AX()) {
      if (!a.axles.includes(ax)) continue;
      pair(`${axle}, ${a.n}`, $(`[data-ax="${ax}"][data-k="${a.k}"][data-b="min"]`, root), $(`[data-ax="${ax}"][data-k="${a.k}"][data-b="max"]`, root), parseAngle);
    }
    pair(`${axle}, ${t('Суммарное схождение в мм')}`, $(`[data-mm="${ax}"][data-b="min"]`, root), $(`[data-mm="${ax}"][data-b="max"]`, root), parseNum);
  }
  for (const [id, name] of [['#cXCam', t('Разница развала лев./прав.')], ['#cXCas', t('Разница кастера лев./прав.')], ['#cThr', t('Угол тяги')]]) {
    if (Number.isNaN(parseAngle($(id, root).value))) out.push(t('{name}: не понял число.', { name }));
  }
  for (const [id, name] of [['#cFrom', t('Год начала выпуска')], ['#cTo', t('Год окончания')]]) {
    if (Number.isNaN(parseNum($(id, root).value))) out.push(t('{name}: не понял число.', { name }));
  }
  if (!parseRim($('#cRim', root).value)) out.push(t('{name}: не понял число.', { name: t('Диаметр обода, дюймы') }));
  return out;
}

function slug(s) { return s.toLowerCase().replace(/[^a-zа-яё0-9]+/gi, '-').replace(/^-|-$/g, ''); }

function draft() {
  const g = id => $(id, root).value.trim();
  const make = g('#cMake'), model = g('#cModel');
  const from = parseInt(g('#cFrom'), 10) || 0;
  const baseId = subject && subject.source_kind === 'catalog' ? subject.id : [slug(make), slug(model), from || ''].filter(Boolean).join('-');
  const id = subject && subject.local ? subject.id : 'my-' + (baseId || 'car');

  const base = own && own.id === id ? structuredClone(own) : {};

  const axle = ax => {
    const was = base[ax] || {};
    const out = { ...was, adjustable: { ...(was.adjustable || {}) } };
    for (const a of AX()) {
      if (!a.axles.includes(ax)) continue;
      const lo = $(`[data-ax="${ax}"][data-k="${a.k}"][data-b="min"]`, root), hi = $(`[data-ax="${ax}"][data-k="${a.k}"][data-b="max"]`, root);
      if (was[a.k] && lo.value.trim() && !touched(lo) && !touched(hi)) continue; // как было, вместе с номиналом
      delete out[a.k];
      if (a.k === 'total_toe') delete out.individual_toe;
      const min = parseAngle(lo.value), max = parseAngle(hi.value);
      if (Number.isFinite(min) && Number.isFinite(max)) out[a.k] = { min, nominal: (min + max) / 2, max };
    }
    for (const k of ['camber', 'caster', 'toe']) {
      const c = $(`[data-adj="${ax}-${k}"]`, root);
      if (c) out.adjustable[k] = c.checked;
    }
    const field = $(`[data-method="${ax}"]`, root), m = field.value.trim();
    for (const k of ['toe', 'camber', 'caster']) {
      if (!out.adjustable[k] || (!m && touched(field))) delete out.adjustable[k + '_method'];
      else if (m && (touched(field) || !out.adjustable[k + '_method'])) out.adjustable[k + '_method'] = m;
    }
    return out;
  };
  const spec = {
    ...base,
    id, make, model, trim: g('#cTrim'), notes: g('#cNotes'),
    year_from: from, year_to: parseInt(g('#cTo'), 10) || 0,
    class: g('#cClass'), front_suspension: g('#cFront'), rear_suspension: g('#cRear'),
    rim_diameter_in: parseRim(g('#cRim')).rim,
    front: axle('front'), rear: axle('rear'),
    conditions: { ...(base.conditions || {}), load: g('#cLoad'), pressure: g('#cPress'), settle: g('#cSettle') },
    source: { added: new Date().toISOString().slice(0, 10), ...(base.source || {}), kind: g('#cKind'), reference: g('#cRef'), contributor: g('#cWho') },
  };
  for (const ax of ['front', 'rear']) {
    const lo = parseNum($(`[data-mm="${ax}"][data-b="min"]`, root).value);
    const hi = parseNum($(`[data-mm="${ax}"][data-b="max"]`, root).value);
    delete spec[ax + '_total_toe_mm'];
    if (Number.isFinite(lo) && Number.isFinite(hi)) spec[ax + '_total_toe_mm'] = { min: lo, max: hi };
  }
  const limit = (el, was) => (was !== undefined && was !== null && !touched(el) ? was : parseAngle(el.value));
  const put = (obj, k, v) => { if (Number.isFinite(v)) obj[k] = v; else delete obj[k]; };
  put(spec.front, 'max_cross_camber', limit($('#cXCam', root), (base.front || {}).max_cross_camber));
  put(spec.front, 'max_cross_caster', limit($('#cXCas', root), (base.front || {}).max_cross_caster));
  put(spec, 'max_thrust_angle', limit($('#cThr', root), base.max_thrust_angle));
  return spec;
}

async function check(andSave) {
  const out = $('#cOut', root);
  const wrong = problems();
  if (wrong.length) {
    out.innerHTML = `<div class="danger-box"><b>${t('Сначала исправьте:')}</b><ul class="plain">${wrong.map(e => `<li>${esc(e)}</li>`).join('')}</ul></div>`;
    out.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    return;
  }
  const spec = draft();
  out.innerHTML = `<span class="spin"></span> ${t('Проверяю…')}`;
  let d;
  try { d = await api('/api/specs/check', { method: 'POST', body: spec }); } catch (e) { out.innerHTML = `<div class="danger-box">${esc(e.message)}</div>`; return; }
  const errs = (d.errors || []).length ? `<div class="danger-box"><b>${t('Так запись не сохранится:')}</b><ul class="plain">${d.errors.map(e => `<li>${esc(e)}</li>`).join('')}</ul></div>` : '';
  const warns = (d.warnings || []).length ? `<div class="warn" style="margin-top:10px"><b>${t('Проверьте:')}</b><ul class="plain">${d.warnings.map(e => `<li>${esc(e)}</li>`).join('')}</ul></div>` : '';
  const res = (d.resolved || []).length ? `<h3>${t('Как программа поняла ваши цифры')}</h3><table class="params"><tbody>
    ${d.resolved.map(x => `<tr><td>${esc(x.axle)}</td><td>${esc(x.name)}</td><td class="v">${esc(x.range)}</td><td class="muted">${esc(x.detail || '')}</td></tr>`).join('')}</tbody></table>` : '';
  out.innerHTML = `${errs}${d.ok ? `<div class="ok-box">${t('Запись корректна.')}${d.verified ? '' : ' ' + t('Источник не заводской — программа будет показывать предупреждение.')}</div>` : ''}${warns}${res}`;

  const file = $('#cFile', root);
  if (d.ok && d.file) {
    file.href = URL.createObjectURL(new Blob([d.file], { type: 'application/json' }));
    file.download = spec.id + '.json';
    file.classList.remove('hidden');
  } else file.classList.add('hidden');

  if (andSave && d.ok) {
    try {
      await api('/api/specs/save', { method: 'POST', body: spec });
      dirty = false;
      await updateSession({ spec_id: spec.id });
      toast(t('Сохранено у вас. Эта запись теперь находится поиском первой.'));
      out.insertAdjacentHTML('beforeend', `<div class="note" style="margin-top:10px">${t('Хотите помочь всем владельцам этой модели? Скачайте файл и пришлите его в проект (github.com/AristarhUcolov/wheel-alignment → Issues), указав, откуда цифры.')}</div>`);
      setTimeout(() => { if (state.screen === 'contrib') go('vehicle'); }, 1200); // ушли сами — не возвращать
    } catch (e) { toast(e.message, true); }
  }
}
