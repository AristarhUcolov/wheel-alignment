// Шаг 3: замер — что меряем, чем меряем и ввод данных.

import { state, on, api, toast, refreshSession, updateSession, h, put, $, $$ } from '../state.js';
import { esc, fmtParam, srcName } from '../fmt.js';
import { t } from '../i18n.js';
import { go, snapshot } from '../app.js';
import { prefs, setPref } from '../prefs.js';
import * as optical from './optical.js';
import * as phone from './phone.js';
import * as manual from './manual.js';
import * as printout from './printout.js';

let root;

const method = () => prefs.method || 'manual';
const scope = () => (state.session && state.session.scope) || '';

// Что меряет каждый способ: да, нет или «зависит» — и чем. Видно сразу, без
// чтения инструкции: например, что телефон на ободе схождение не меряет.
const METHODS = () => [
  { id: 'manual', name: t('Руками'), desc: t('Угломер или отвес, струна или рулетка. Стоит как один заезд на СТО.'),
    caps: [['yes', t('Развал'), t('угломер или отвес')], ['yes', t('Кастер'), t('с поворотными кругами')], ['yes', t('Схождение'), t('струна или рулетка')]] },
  { id: 'phone', name: t('Телефон на колесе'), desc: t('Телефон прикладывается к ободу и передаёт углы по Wi-Fi в реальном времени.'),
    caps: [['yes', t('Развал'), t('вживую')], ['yes', t('Кастер'), t('с поворотными кругами')], ['no', t('Схождение'), t('нужна рулетка или струна')]] },
  { id: 'optical', name: t('Камера и мишени'), desc: t('Печатные шахматные мишени на колёсах и фотоаппарат или телефон.'), beta: true,
    caps: [['yes', t('Развал'), ''], ['yes', t('Кастер'), t('в живом режиме')], ['yes', t('Схождение'), scope() ? t('сумма оси') : t('и угол тяги')]] },
  { id: 'printout', name: t('Распечатка со стенда'), desc: t('Были на СТО? Впишите числа с листа — программа объяснит их и сверит с допусками.'),
    caps: [['dep', t('Развал'), ''], ['dep', t('Кастер'), ''], ['dep', t('Схождение'), t('что есть на листе')]] },
  { id: 'sensor', name: t('Свой датчик'), desc: t('Самодельная голова на ESP32 или любой прибор, умеющий отправить JSON.'),
    caps: [['dep', t('Развал'), ''], ['dep', t('Кастер'), ''], ['dep', t('Схождение'), t('что умеет датчик')]] },
  { id: 'demo', name: t('Демонстрация'), desc: t('Учебная машина: всё как на настоящей, но без машины.'),
    caps: [['yes', t('Развал'), ''], ['yes', t('Кастер'), ''], ['yes', t('Схождение'), t('без машины')]] },
];

const CAP = { yes: '✓', no: '✕', dep: '?' };
// Неповоротная ось кастера не имеет — и говорить о нём незачем.
const capsOf = m => m.caps.filter(([, name]) => scope() !== 'rear' || name !== t('Кастер'));

// Способ замера выбирают здесь, в приветствии и на шаге «Подготовка».
export function setMethod(m) {
  if (m === method()) return;
  setPref('method', m);
  if (root && root.classList.contains('active')) { renderMethods(); renderBody(); }
}

export function mount(el) {
  root = el;
  root.innerHTML = `
    <h1>${t('Замер')}</h1>
    <p class="lede">${t('Выберите, чем будете мерить. Данные сразу попадают на экран «Регулировка» — там видно, что в допуске, а что нет, и стрелки двигаются, пока вы крутите регулировку.')}</p>
    <div class="ways" id="mScope"></div>
    <div class="method-cards" id="mMethods" role="group" aria-label="${t('Способ замера')}"></div>
    <p class="muted small under-cards">${t('Способы можно сочетать: например, развал и кастер — телефоном, схождение — струной или рулеткой. Программа сведёт всё на одном экране.')}</p>
    <div id="mBody"></div>
    <div class="actions" id="mActions"></div>`;
  on('frame', updateMini);
  on('session', () => {
    if (state.screen !== 'measure') return;
    renderActions();
    const form = { manual, printout }[method()];
    if (form) form.sync($('#mBody', root));
  });
  // Другая машина: поля прежней — пустые, а не перенесённые.
  on('job', () => { if (root.classList.contains('active')) show(); });
}

export function show() {
  renderScope();
  renderMethods();
  renderBody();
  renderActions();
}

// ── Вся машина или одна ось ──────────────────────────────────────────

const SCOPES = () => [
  ['', t('Вся машина'), ''],
  ['front', t('Только передняя ось'), t('Куда смотрит задняя ось, останется неизвестно: схождение выйдет верным, а руль на прямой может стоять криво. Если задняя ось на этой машине регулируется, измерьте и её.')],
  ['rear', t('Только задняя ось или прицеп'), t('Переднюю ось программа не спрашивает и в отчёт не пишет. У прицепа это и есть весь замер.')],
];

function renderScope() {
  const box = $('#mScope', root);
  const cur = SCOPES().find(([id]) => id === scope()) || SCOPES()[0];
  box.innerHTML = `<div class="way"><span id="wayP">${t('Что меряем')}</span>
    <div class="seg" role="group" aria-labelledby="wayP">${SCOPES().map(([id, name]) =>
      `<button data-scope="${id}" aria-pressed="${id === cur[0]}">${name}</button>`).join('')}</div></div>
    ${cur[2] ? `<p class="muted small">${cur[2]}</p>` : ''}`;
  $$('[data-scope]', box).forEach(b => b.onclick = async () => {
    try {
      await updateSession({ scope: b.dataset.scope });
      renderScope();
      renderMethods();
      renderBody();
      $(`[data-scope="${b.dataset.scope}"]`, root).focus({ preventScroll: true });
    } catch (e) { toast(e.message, true); }
  });
}

function renderMethods() {
  const box = $('#mMethods', root);
  box.innerHTML = METHODS().map(m => `
    <button class="method${m.id === method() ? ' on' : ''}" data-m="${m.id}" aria-pressed="${m.id === method() ? 'true' : 'false'}">
      <b>${m.name}${m.beta ? ` <span class="badge unverified">${t('бета')}</span>` : ''}</b>
      <span>${m.desc}</span>
      <span class="caps">${capsOf(m).map(([k, name, how]) =>
        `<span class="cap ${k}"><i aria-hidden="true">${CAP[k]}</i> ${name}${how ? ` <small>— ${how}</small>` : ''}</span>`).join('')}</span>
    </button>`).join('');
  $$('.method', box).forEach(b => b.onclick = () => {
    const was = method();
    setPref('method', b.dataset.m);
    renderMethods();
    renderBody();
    $(`.method[data-m="${b.dataset.m}"]`, root).focus({ preventScroll: true });
    // Карточки способов занимают пол-экрана — сразу к тому, что выбрали.
    if (was !== b.dataset.m) $('#mBody', root).scrollIntoView({ behavior: 'smooth', block: 'start' });
  });
}

function renderActions() {
  const ss = state.session || {};
  const box = $('#mActions', root);
  if (!box) return;
  box.innerHTML = `
    <button class="btn primary" id="mLive">${t('Открыть экран регулировки →')}</button>
    <button class="btn" id="mBefore">${ss.has_before ? t('Переснять «до»') : t('Зафиксировать «до»')}</button>
    ${ss.has_before ? `<button class="btn" id="mAfter">${t('Зафиксировать «после»')}</button>` : ''}
    <span class="muted small">${t('«До» — состояние до регулировки, для отчёта: в снимок попадает всё, что уже измерено.')}</span>`;
  $('#mLive', box).onclick = () => go('live');
  $('#mBefore', box).onclick = () => snapshot('before');
  const after = $('#mAfter', box);
  if (after) after.onclick = () => snapshot('after');
}

function renderBody() {
  const body = $('#mBody', root);
  body.innerHTML = '';
  const m = method();
  if (m === 'manual') manual.render(body, updateMini);
  else if (m === 'phone') phone.render(body);
  else if (m === 'optical') optical.render(body);
  else if (m === 'printout') printout.render(body);
  else if (m === 'sensor') sensor(body);
  else demo(body);
  updateMini();
}

// Что сейчас на экране регулировки у этого колеса или оси — рядом с полями.
function updateMini() {
  if (state.screen !== 'measure' || !root) return;
  if (method() === 'printout') printout.update($('#mBody', root));
  const P = state.frame ? state.frame.params : {};
  const show = key => {
    const p = P[key];
    const color = !p || !p.has ? 'var(--dim)' : ({ good: 'var(--green)', bad: 'var(--red)', marginal: 'var(--amber)' }[p.status] || 'var(--text)');
    // Показание не отсюда: иначе непонятно, почему поля пусты, а число есть.
    const from = p && p.has && p.src && p.src !== 'manual' ? ` <small>${esc(srcName(p.src))}</small>` : '';
    return `<span style="color:${color}">${fmtParam(key, p, state.units)}</span>${from}`;
  };
  $$('[data-mini]', root).forEach(el => put(el, `${show('camber_' + el.dataset.mini)} · ${show('toe_' + el.dataset.mini)}`));
  $$('[data-mini-axle]', root).forEach(el => put(el, show(el.dataset.miniAxle + '_total_toe')));
}

// ── Свой датчик ──────────────────────────────────────────────────────

function sensor(body) {
  const origin = location.origin;
  body.append(h(`<div class="panel" style="max-width:980px">
    <h2 style="margin-top:0">${t('Открытый протокол для датчиков')}</h2>
    <p>${t('Любое устройство в вашей сети может присылать углы программе: самодельная голова на ESP32 с инклинометром, лазерный указатель схождения со шкалой, промышленный угломер с последовательным портом. Одно JSON-сообщение на показание или массив сообщений — запросом POST на адрес:')}</p>
    <pre class="note" style="font-size:13px;overflow:auto">${esc(origin)}/api/live/sample</pre>
    <pre class="note" style="font-size:13px;overflow:auto">{"source": "esp32-left", "wheel": "FL", "camber": -0.52, "toe": 0.08}</pre>
    <ul class="plain">
      <li>${t('source — имя датчика, обязательно; по нему он виден в строке состояния.')}</li>
      <li>${t('wheel — FL, FR, RL или RR (переднее левое, переднее правое, заднее левое, заднее правое).')}</li>
      <li>${t('camber, toe, caster — в градусах, любые из них. Развал «+» — верх колеса наружу, схождение «+» — колесо повёрнуто передним краем к центру машины.')}</li>
      <li>${t('Частота — до 20 раз в секунду; программа сама сглаживает и определяет, что показания устоялись.')}</li>
    </ul>
    <div class="warn" style="margin-top:10px">${t('Этот адрес виден только с этого компьютера. Чтобы отправлять с другого устройства, нажмите «Телефон» вверху экрана: рядом с QR-кодом есть адрес, допишите к нему /sample. Сертификат там самоподписанный — проверку сертификата в датчике отключите.')}</div>
    <h3>${t('Сейчас подключены')}</h3>
    <div id="sensList" class="muted">—</div>
  </div>`));
  const upd = () => {
    const el = $('#sensList', body);
    if (!el) return;
    const src = (state.frame && state.frame.sources || []).filter(s => s.kind === 'sensor');
    put(el, src.length ? src.map(s => `<span class="src-pill ${s.online ? 'on' : 'off'}">${esc(s.name)} · ${esc(s.wheel)}</span>`).join(' ') : t('Ни одного датчика.'));
  };
  upd();
  const off = on('frame', () => { if (!document.body.contains(body)) off(); else upd(); });
}

// ── Демонстрация ─────────────────────────────────────────────────────

function demo(body) {
  const running = state.session && state.session.sim_running;
  body.append(h(`<div class="panel" style="max-width:980px">
    <h2 style="margin-top:0">${t('Учебная машина')}</h2>
    <p>${t('Переднеприводный седан с типичными перекосами: развал по бортам разный, правое колесо смотрит наружу, задняя ось чуть уводит вправо. Показания «шумят» и запаздывают, как у настоящего датчика, а кастер и развал при регулировке тянут за собой схождение — ровно поэтому схождение регулируют последним.')}</p>
    <ul class="plain">
      <li>${t('На экране регулировки нажмите на любой угол — справа откроется, что это и чем регулируется, а кнопки и стрелки ← → «крутят» регулятор.')}</li>
      <li>${t('F10 «Авторегулировка» — программа сама приведёт углы в допуск в правильном порядке.')}</li>
      <li>${t('Для оценки «в норме / не в норме» выберите автомобиль или ориентир по классу на шаге 1.')}</li>
    </ul>
    <div class="actions">
      <button class="btn primary" id="dStart">${running ? t('Открыть экран регулировки') : t('Запустить демонстрацию')}</button>
      ${running ? `<button class="btn" id="dRestart">${t('Начать заново')}</button><button class="btn danger" id="dStop">${t('Остановить')}</button>` : ''}
    </div>
  </div>`));
  $('#dStart', body).onclick = async () => {
    try {
      if (!running) await api('/api/sim', { method: 'POST', body: { action: 'start' } });
      await refreshSession();
      go('live');
    } catch (e) { toast(e.message, true); }
  };
  const r = $('#dRestart', body), s = $('#dStop', body);
  if (r) r.onclick = () => api('/api/sim', { method: 'POST', body: { action: 'restart' } })
    .then(() => toast(t('Машина снова разрегулирована'))).catch(e => toast(e.message, true));
  if (s) s.onclick = async () => {
    try { await api('/api/sim', { method: 'POST', body: { action: 'stop' } }); await refreshSession(); } catch (e) { toast(e.message, true); }
    renderBody();
  };
}
