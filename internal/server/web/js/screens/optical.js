// Замер камерой: мишени, калибровка и три способа — развал одного колеса по
// фото, полный замер по фото и живой режим с телефоном на штативе.
// Вся обработка снимков — в Go, без OpenCV.

import { state, on, api, toast, refreshSession, h, $, $$ } from '../state.js';
import { wheelsOf, esc, fmtDM, fmtDay } from '../fmt.js';
import { t } from '../i18n.js';
import { go } from '../app.js';
import { kit, loadKit, saveKit, boardName, boardPicker } from '../boards.js';
import { flushForm } from '../form.js';
import { reload } from './manual.js';
import { targets } from './targets.js';
import { livecam } from './livecam.js';

const scope = () => (state.session && state.session.scope) || '';

let tab = '';

// Снимки выбирают долго, а считаются они минутами: заглянуть на другой экран и
// вернуться — не повод начинать сначала. Калибровка принадлежит камере, а
// снимки колёс — машине: с ней и уходят.
const kept = new Map();
on('job', () => { for (const k of kept.keys()) if (k !== 'calib') kept.delete(k); });

function keep(key, build) {
  if (!kept.has(key)) {
    const el = document.createElement('div');
    build(el);
    kept.set(key, el);
  }
  const el = kept.get(key);
  el.sync(); // мишени или камеру могли сменить на другой вкладке
  return el;
}

const TABS = () => [
  ['targets', t('1. Мишени')], ['calib', t('2. Калибровка камеры')],
  ['camber', t('Развал по фото')], ['full', t('Полный замер')], ['livecam', t('Живой режим')],
];

export function render(body) {
  const panel = h(`<div class="panel">
    <div class="tabs" id="oTabs">${TABS().map(([id, name]) => `<button class="tab" data-tab="${id}">${name}</button>`).join('')}</div>
    <div id="oBody"></div>
  </div>`);
  body.append(panel);
  const box = $('#oBody', panel);
  const draw = to => {
    tab = to;
    $$('.tab', panel).forEach(b => {
      b.classList.toggle('on', b.dataset.tab === tab);
      b.setAttribute('aria-pressed', b.dataset.tab === tab);
    });
    box.replaceChildren();
    if (tab === 'targets') targets(box, scope());
    else if (tab === 'livecam') livecam(box, scope());
    else if (tab === 'calib') box.append(keep('calib', el => calib(el)));
    else box.append(keep(`${tab}/${scope()}`, tab === 'camber' ? camber : full));
  };
  box.onclick = ev => {
    const b = ev.target.closest('[data-tab]');
    if (b) { draw(b.dataset.tab); $(`#oTabs [data-tab="${b.dataset.tab}"]`, panel).focus({ preventScroll: true }); }
  };
  $$('#oTabs .tab', panel).forEach(b => b.onclick = () => draw(b.dataset.tab));
  // Начинают с мишеней и калибровки; у кого камера уже есть — сразу с замера.
  loadKit().then(() => {
    if (panel.isConnected) draw(tab || (kit.photo_camera ? 'full' : kit.cameras.length ? 'livecam' : 'targets'));
  }).catch(e => toast(e.message, true));
}

// ── Общее ────────────────────────────────────────────────────────────

// Поле для файлов: выбрать щелчком, с клавиатуры или перетащить.
function fileZone(label) {
  const el = h(`<label class="filedrop"><input type="file" class="sr-only" accept="image/png,image/jpeg,.heic,.heif" multiple><span></span></label>`);
  const inp = $('input', el), say = $('span', el);
  const show = () => {
    const heic = [...inp.files].some(f => /\.hei[cf]$/i.test(f.name));
    if (heic) inp.value = '';
    el.classList.toggle('ready', inp.files.length > 0);
    say.textContent = heic ? t('Эти снимки в формате HEIC, а нужен JPEG. На iPhone: Настройки → Камера → Форматы → «Наиболее совместимые» — и переснимите, или сохраните снимки как JPEG.')
      : inp.files.length ? t('Выбрано файлов: {n}', { n: inp.files.length }) : label;
    el.dispatchEvent(new Event('changed'));
  };
  inp.onchange = show;
  el.ondragover = ev => { ev.preventDefault(); el.classList.add('over'); };
  el.ondragleave = () => el.classList.remove('over');
  el.ondrop = ev => {
    ev.preventDefault();
    el.classList.remove('over');
    if (ev.dataTransfer.files.length) { inp.files = ev.dataTransfer.files; show(); }
  };
  el.files = () => [...inp.files];
  say.textContent = label;
  return el;
}

// Какой камерой снимают: программа помнит последнюю откалиброванную.
function cameraLine(changed) {
  const el = document.createElement('div');
  el.sync = () => {
    const c = kit.photo_camera;
    el.className = c ? 'camline' : 'camline warn';
    el.innerHTML = `<span>${c ? t('Камера: снимки {size}, откалибрована {date}', { size: esc(c.size), date: fmtDay(c.at) })
      : t('Камера ещё не откалибрована, а без этого углы по снимкам не посчитать.')}</span>
      ${c ? '' : `<button class="btn small" data-tab="calib">${t('Откалибровать')}</button>`}
      <label class="btn small">${c ? t('Другая камера: файл camera.json') : t('Есть файл camera.json')}<input type="file" class="sr-only" accept="application/json,.json"></label>`;
    $('input', el).onchange = async ev => {
      try {
        let file;
        try { file = JSON.parse(await ev.target.files[0].text()); } catch { throw new Error(t('Это не файл калибровки camera.json')); }
        await saveKit({ photo_camera: file });
        toast(t('Камера запомнена'));
      } catch (e) { toast(e.message, true); }
      el.sync();
      changed();
    };
  };
  return el;
}

const photoTips = () => `<details class="help"><summary>${t('Как снимать и как перенести снимки с телефона')}</summary><div><ul class="plain">
  <li>${t('Обычный режим камеры, 12 мегапикселей, без зума, портретного режима и фильтров — один и тот же при калибровке и при замере.')}</li>
  <li>${t('Снимайте резко и без бликов на бумаге; телефон — на опоре или в твёрдых руках.')}</li>
  <li>${t('Переносите снимки файлами: кабелем, через облако, почтой. Мессенджеры их уменьшают, и калибровка к ним уже не подходит.')}</li>
  <li>${t('iPhone хранит снимки в HEIC, а нужен JPEG: Настройки → Камера → Форматы → «Наиболее совместимые».')}</li>
</ul></div></details>`;

const warnList = w => (w && w.length) ? `<ul class="plain warn" style="padding-left:28px">${w.map(x => `<li>${esc(x)}</li>`).join('')}</ul>` : '';

// Снимки по порядку имён и что с ними не так — словами: подсказку над точкой
// с клавиатуры или пальцем не прочесть.
function frameStrip(frames, of = '') {
  if (!frames || !frames.length) return '';
  const why = new Map();
  for (const f of frames) if (!f.ok && f.error) why.set(f.error, [...(why.get(f.error) || []), f.name || f.index + 1]);
  return `<div class="frame-strip">${frames.map(f => `<div class="frame-dot ${f.ok ? 'ok' : 'bad'}" title="${esc([f.name, f.error || t('СКО {v} пикс', { v: (f.rms_px || 0).toFixed(2) })].filter(Boolean).join(': '))}">${f.index + 1}</div>`).join('')}</div>
    ${why.size ? `<ul class="plain muted small">${[...why].map(([e, names]) => `<li>${of ? `${esc(of)}, ` : ''}${esc(names.join(', '))} — ${esc(e)}</li>`).join('')}</ul>` : ''}`;
}

// Кнопка расчёта: недоступна, пока чего-то не хватает, — и сказано чего.
function runner(box, id, missing, waiting, work) {
  const btn = $(`#${id}Run`, box), prog = $(`#${id}Prog`, box);
  let busy = false;
  const ready = () => {
    if (busy) return;
    const need = missing();
    btn.disabled = need.length > 0;
    prog.textContent = need.length ? t('Осталось: {what}.', { what: need.join('; ') }) : '';
  };
  btn.onclick = async () => {
    busy = btn.disabled = true;
    prog.innerHTML = `<span class="spin"></span> ${waiting()}`;
    try { await work($(`#${id}Res`, box)); } finally { busy = false; ready(); }
  };
  return ready;
}

const sizeTo = (fd, prefix, b) => { for (const k of ['cols', 'rows', 'square_mm']) fd.append(prefix + k, b[k]); };
const failed = (box, e) => { box.innerHTML = `<div class="danger-box">${esc(e.message)}</div>${frameStrip(e.data && e.data.frames)}`; };

// ── Калибровка ───────────────────────────────────────────────────────

function calib(box) {
  box.append(h(`<div>
    <p class="muted">${t('Нужна один раз для каждой камеры: программа её запомнит. Снимите любую из мишеней 10–20 раз под разными углами и по всем углам кадра — той же камерой и с тем же увеличением, какими будете мерить, — и загрузите снимки.')}</p>
    <div id="cBoard"></div>
    <div id="cZone"></div>
    <div class="actions"><button class="btn primary" id="cRun" disabled>${t('Откалибровать')}</button><span id="cProg" class="muted"></span></div>
    <div id="cRes" aria-live="polite"></div>
    ${photoTips()}
    <p class="muted small">${t('Для живого режима камеру калибруют на самом телефоне: «Телефон как камера» → «Калибровка камеры».')}</p>
  </div>`));
  const board = boardPicker('cPick', t('Какую мишень снимали'), () => 'RL');
  $('#cBoard', box).append(board);
  const zone = fileZone(t('Выберите снимки мишени (можно сразу все)'));
  $('#cZone', box).append(zone);
  const ready = runner(box, 'c', () => zone.files().length < 3 ? [t('снимки мишени, 10–20 штук')] : [],
    () => t('Обрабатываю {n} снимков — до минуты…', { n: zone.files().length }), async res => {
      const fd = new FormData();
      sizeTo(fd, '', board.board());
      for (const f of zone.files()) fd.append('images', f);
      try {
        const d = await api('/api/optical/calibrate', { method: 'POST', form: fd });
        const grade = {
          good: ['good', t('хорошая — можно измерять')],
          ok: ['', t('приемлемая, но см. замечания')],
          bad: ['bad', t('плохая — переснимите серию')],
        }[d.quality] || ['', ''];
        const blob = URL.createObjectURL(new Blob([JSON.stringify(d.camera, null, 2)], { type: 'application/json' }));
        res.innerHTML = `
          <div class="metrics">
            <div class="metric"><div class="v ${grade[0]}">${d.rms_px.toFixed(3)}</div><div class="k">${t('СКО, пикс')}</div></div>
            <div class="metric"><div class="v">${d.views_used}</div><div class="k">${t('кадров учтено')}</div></div>
            <div class="metric"><div class="v">${Math.round(d.tilt_spread_deg)}°</div><div class="k">${t('разброс наклона')}</div></div>
            <div class="metric"><div class="v">${Math.round(d.coverage_fraction * 100)}%</div><div class="k">${t('покрытие кадра')}</div></div>
          </div>
          <p><b>${t('Качество калибровки: {q}', { q: grade[1] })}</b></p>
          ${d.quality === 'bad' ? '' : `<div class="ok-box">${t('Программа запомнила эту камеру — калибровать её снова не нужно.')}</div>
          <div class="actions"><button class="btn primary" data-tab="full">${t('Полный замер')}</button><button class="btn" data-tab="camber">${t('Развал по фото')}</button>
            <a class="btn" href="${blob}" download="camera.json">${t('Сохранить camera.json')}</a>
            <span class="muted small">${t('Файл пригодится на другом компьютере.')}</span></div>`}
          ${warnList(d.warnings)}`;
        await loadKit();
      } catch (e) { failed(res, e); }
    });
  zone.addEventListener('changed', ready);
  box.sync = () => { board.sync(); ready(); };
}

// ── Развал по фото ───────────────────────────────────────────────────

function camber(box) {
  box.append(h(`<div>
    <p class="muted">${t('Вывесите колесо и закрепите на диске мишень. Камеру поставьте сбоку на опору, строго по уровню: её наклон целиком войдёт в развал. Сделайте 4–6 снимков, проворачивая колесо на 10–20° между ними, — программа найдёт ось вращения колеса.')}</p>
    <div id="kCam"></div>
    <div class="cols2">
      <label class="f">${t('Какое колесо')}<select id="kPos">${wheelsOf(scope()).map(w => `<option value="${w.key}">${w.name}</option>`).join('')}</select></label>
      <div id="kBoard"></div>
    </div>
    <div id="kZone"></div>
    <div class="actions"><button class="btn primary" id="kRun" disabled>${t('Измерить развал')}</button><span id="kProg" class="muted"></span></div>
    <div id="kRes" aria-live="polite"></div>
    ${photoTips()}
  </div>`));
  const pos = $('#kPos', box);
  const board = boardPicker('kPick', t('Мишень на колесе'), () => pos.value);
  $('#kBoard', box).append(board);
  const zone = fileZone(t('Снимки колеса (4–6 штук)'));
  $('#kZone', box).append(zone);
  const missing = () => [
    ...(kit.photo_camera ? [] : [t('калибровка камеры')]),
    ...(zone.files().length < 3 ? [t('снимки колеса, не меньше трёх')] : []),
  ];
  const ready = runner(box, 'k', missing, () => t('Распознаю мишень…'), async res => {
    const fd = new FormData();
    fd.append('position', pos.value);
    sizeTo(fd, '', board.board());
    for (const f of zone.files()) fd.append('images', f);
    try {
      const d = await api('/api/optical/camber', { method: 'POST', form: fd });
      res.innerHTML = `
        <div class="metrics">
          <div class="metric"><div class="v">${fmtDM(d.camber_deg)}</div><div class="k">${t('развал, {wheel}', { wheel: esc(d.position_ru.toLowerCase()) })}</div></div>
          <div class="metric"><div class="v">${d.runout_deg.toFixed(1)}°</div><div class="k">${t('биение мишени')}</div></div>
          <div class="metric"><div class="v ${d.sweep_deg >= 15 ? '' : 'bad'}">${Math.round(d.sweep_deg)}°</div><div class="k">${t('поворот колеса')}</div></div>
          <div class="metric"><div class="v">${d.axis_residual_mm.toFixed(1)}</div><div class="k">${t('разброс оси, мм')}</div></div>
        </div>
        ${frameStrip(d.frames)}
        <div class="actions"><button class="btn" id="kSend">${t('Показать на экране регулировки')}</button></div>
        ${warnList(d.warnings)}`;
      // Программа хранит это число там же, где введённые руками: форма должна
      // узнать о нём, иначе вернула бы на экран прежнее.
      $('#kSend', res).onclick = async () => {
        try {
          await flushForm();
          await api('/api/live/manual', { method: 'POST', body: { wheel: d.position, camber: d.camber_deg } });
          await refreshSession();
          reload();
          go('live');
        } catch (e) { toast(e.message, true); }
      };
    } catch (e) { failed(res, e); }
  });
  const cam = cameraLine(ready);
  $('#kCam', box).append(cam);
  pos.onchange = board.sync;
  zone.addEventListener('changed', ready);
  box.sync = () => { cam.sync(); board.sync(); ready(); };
}

// ── Полный замер ─────────────────────────────────────────────────────

function full(box) {
  // У одной оси оба колеса видны с одной мишенью на полу — связывать нечего.
  const axle = scope(), wheels = wheelsOf(axle);
  box.append(h(`<div>
    <p class="muted">${t('В каждый кадр вместе с мишенью на колесе должна попадать мишень на полу. Её плоскость служит плоскостью дороги, поэтому камеру можно держать в руках и переносить между колёсами.')}</p>
    <div id="fCam"></div>
    <h3>${axle ? t('Мишень на полу') : t('Мишени на полу')}</h3>
    <p id="fFloor"></p>
    ${axle ? '' : `<label class="chk" id="fOne"><input type="checkbox" id="oneRef"><span>${t('Хватит одной мишени на полу: она видна от всех четырёх колёс')}</span></label>
    <div id="linkRow"></div>`}
    <h3>${t('Снимки колёс — по 4–6 кадров, проворачивая колесо на 10–20°')}</h3>
    <div class="wheelgrid" id="fWheels"></div>
    <div class="actions"><button class="btn primary" id="fRun" disabled>${t('Рассчитать сход-развал')}</button><span id="fProg" class="muted"></span></div>
    <div id="fRes" aria-live="polite"></div>
    ${photoTips()}
  </div>`));

  const link = fileZone(t('Связующие снимки: в кадре видны ОБЕ напольные мишени (снимайте с поднятых рук)'));
  const one = () => !!axle || kit.refs.length < 2 || $('#oneRef', box).checked;
  const cards = wheels.map(w => {
    const el = h(`<div class="wcard" data-photos="${w.key}"><h3>${w.name}</h3></div>`);
    const board = boardPicker('fPick' + w.key, t('Мишень на колесе'), () => w.key);
    const ref = h(`<label class="f" style="margin-top:8px">${t('Мишень на полу в кадре')}<select><option value="0">${t('Передняя')}</option><option value="1"${w.front ? '' : ' selected'}>${t('Задняя')}</option></select></label>`);
    const zone = fileZone(t('Выбрать снимки'));
    el.append(board, ref, zone);
    $('#fWheels', box).append(el);
    return { w, board, ref, zone };
  });

  const missing = () => {
    const wait = cards.filter(c => c.zone.files().length < 3).map(c => c.w.name.toLowerCase());
    return [
      ...(kit.photo_camera ? [] : [t('калибровка камеры')]),
      ...(one() || link.files().length ? [] : [t('связующий снимок')]),
      ...(wait.length ? [t('снимки колёс, от трёх на каждое ({wheels})', { wheels: wait.join(', ') })] : []),
    ];
  };
  const ready = runner(box, 'f', missing, () => t('Распознаю мишени на всех кадрах — до нескольких минут…'), async res => {
    const fd = new FormData();
    if (state.session && state.session.vehicle) fd.append('spec_id', state.session.vehicle.id);
    sizeTo(fd, 'ref0_', kit.refs[0]);
    if (!one()) {
      sizeTo(fd, 'ref1_', kit.refs[1]);
      for (const f of link.files()) fd.append('images_link', f);
    }
    for (const { w, board, ref, zone } of cards) {
      sizeTo(fd, `wheel_${w.key}_`, board.board());
      fd.append('ref_' + w.key, one() ? '0' : $('select', ref).value);
      for (const f of zone.files()) fd.append('images_' + w.key, f);
    }
    try {
      const d = await api('/api/optical/align', { method: 'POST', form: fd });
      const rows = (d.optical || []).map(o => `<tr><td>${esc(o.position_ru)}</td><td class="v">${o.used}/${o.total}</td>
        <td class="v">${Math.round(o.sweep_deg)}°</td><td class="v">${o.runout_deg.toFixed(1)}°</td><td class="v">${o.axis_residual_mm.toFixed(1)}</td></tr>`).join('');
      res.innerHTML = `
        <div class="ok-box" style="margin-top:12px">${t('Замер выполнен — углы переданы на экран регулировки.')}</div>
        <div class="scroll-x"><table class="params" style="margin-top:10px"><thead><tr><th>${t('Колесо')}</th><th>${t('Кадров')}</th><th>${t('Поворот')}</th><th>${t('Биение мишени')}</th><th>${t('Разброс оси, мм')}</th></tr></thead><tbody>${rows}</tbody></table></div>
        ${(d.optical || []).filter(o => o.used < o.total).map(o => frameStrip(o.frames, o.position_ru)).join('')}
        ${warnList(d.result && d.result.warnings)}
        <div class="actions"><button class="btn primary" id="fGo">${t('Открыть экран регулировки →')}</button></div>`;
      $('#fGo', res).onclick = () => go('live');
    } catch (e) { failed(res, e); }
  });

  const cam = cameraLine(ready);
  $('#fCam', box).append(cam);
  [link, ...cards.map(c => c.zone)].forEach(z => z.addEventListener('changed', ready));
  const floor = () => {
    const [front, rear] = kit.refs;
    $('#fFloor', box).innerHTML = `${axle
      ? t('{board}. Положите её посередине, перед осью или за ней, чтобы она была видна и слева, и справа, и не двигайте, пока не снимете оба колеса.', { board: boardName(front) })
      : one() ? t('{board}. Она должна быть видна от всех четырёх колёс; не двигайте её до конца съёмки.', { board: boardName(front) })
        : t('Спереди: {front}. Сзади: {rear}. Одну мишень не видно от всех колёс — мешает машина, поэтому их две. Не двигайте их до конца съёмки.', { front: boardName(front), rear: boardName(rear) })}
      <button class="linklike" data-tab="targets">${t('Изменить размеры')}</button>`;
    cards.forEach(c => c.ref.classList.toggle('hidden', one()));
    if (!axle) {
      $('#fOne', box).classList.toggle('hidden', !rear);
      $('#linkRow', box).classList.toggle('hidden', one());
    }
  };
  if (!axle) {
    $('#linkRow', box).append(link);
    $('#oneRef', box).onchange = () => { floor(); ready(); };
  }
  box.sync = () => {
    cam.sync();
    cards.forEach(c => c.board.sync());
    floor();
    ready();
  };
}
