// Вкладка «Мишени»: что напечатать для этой работы и какого размера вышло.

import { api, toast, h, $, $$ } from '../state.js';
import { WHEELS, wheelsOf, esc } from '../fmt.js';
import { t } from '../i18n.js';
import { kit, saveKit, boardName, SIZE, sizeInput, readBoard } from '../boards.js';

// Одна мишень на все колёса — на одном листе A4.
const ONE = { cols: 8, rows: 5, square_mm: 25 };
// На пол: большие — для типографии, поменьше — для домашнего принтера. Меньше
// 60 мм нельзя: издалека, на связующем снимке, клетки уже не разобрать.
const FLOOR = square_mm => [{ cols: 7, rows: 6, square_mm }, { cols: 6, rows: 5, square_mm }];

let paper = 'a4';

export function targets(box, axle) {
  box.append(h(`<div>
    <p class="muted">${t('Мишень — шахматная доска на листе бумаги: по ней камера видит, как стоит колесо. Закрепить её на диске можно как угодно криво: программа находит ось вращения самого колеса, и перекос крепления уходит.')}</p>
    <ul class="plain">
      <li>${t('<b>Только развал.</b> Хватит одной мишени: снимайте колёса по очереди.')}</li>
      <li>${axle ? t('<b>Развал и схождение оси.</b> По мишени на колесо и одна на пол, между ними.')
    : t('<b>Развал, схождение и угол тяги.</b> По мишени на каждое колесо и две разные на пол, спереди и сзади: они связывают колёса между собой.')}</li>
    </ul>

    <h3>${t('Печать мишеней')}</h3>
    <div class="row" style="gap:10px;align-items:flex-end">
      <label class="f" style="min-width:180px">${t('Бумага')}<select id="lPaper">
        <option value="a4">A4</option><option value="a3">A3</option><option value="letter">Letter</option>
        <option value="single">${t('Один лист по размеру мишени (типография, плоттер)')}</option></select></label>
      <a class="btn primary" id="lPrintWheels" download="wheel-targets.pdf">${t('PDF: мишени колёс')}</a>
      <a class="btn" id="lPrintFloor" download="floor-targets.pdf">${axle ? t('PDF: мишень на пол') : t('PDF: мишени на пол')}</a>
    </div>
    <div id="lPlan"></div>
    <div class="note small" id="lFloor" style="margin-top:10px"></div>
    <ul class="plain muted small" style="margin-top:8px">
      <li>${t('Печатайте в масштабе 100 % («Фактический размер»), без «Вписать в страницу». Затем измерьте линейку внизу листа: ровно 100 мм. Если нет — принтер масштабирует, и настоящий размер клетки надо вписать ниже.')}</li>
      <li>${t('Мишень должна быть плоской: наклейте на фанеру, ДСП, стекло или композитную панель. Изогнутая бумага даёт ошибку сильнее кривого крепления.')}</li>
      <li>${t('Мишень из нескольких листов: обрежьте листы по меткам у краёв и сложите встык — узор продолжается с листа на лист. Напольную мишень проще заказать одним листом в типографии.')}</li>
    </ul>

    <h3>${t('Размеры на вашей распечатке')}</h3>
    <p class="muted small">${t('Измерьте клетку штангенциркулем: пять клеток подряд, разделить на пять. Напечатали свои мишени — впишите их; программа будет искать на снимках именно эти. Углы считают внутренние, где сходятся четыре клетки: доска 10×7 клеток — это 9×6 углов. Сумма должна быть нечётной (9+6=15), иначе не понять, где у мишени верх.')}</p>
    <div class="scroll-x"><table class="params sizes"><thead><tr><th>${t('Мишень')}</th>${SIZE.map(f => `<th>${f[2]()}</th>`).join('')}</tr></thead><tbody id="lTargets"></tbody></table></div>
    <div class="actions"><button class="btn primary" id="lSave">${t('Сохранить размеры мишеней')}</button><button class="btn" id="lKind"></button></div>
    <p class="muted small" id="lMode"></p>
  </div>`));

  // Одна ось: печатать все шесть мишеней ни к чему.
  const ids = () => ({
    wheels: kit.distinct && axle ? wheelsOf(axle).map(w => w.key).join(',') : 'wheels',
    floor: axle ? 'floor1' : 'floor',
  });
  const pdf = which => `/api/targets/pdf?which=${which}&paper=${paper}`;
  const plan = () => {
    const { wheels, floor } = ids();
    $('#lPrintWheels', box).href = pdf(wheels);
    $('#lPrintFloor', box).href = pdf(floor);
    api(`/api/targets/plan?which=${wheels},${floor}&paper=${paper}`).then(list => {
      $('#lPlan', box).innerHTML = `<div class="scroll-x"><table class="params" style="margin-top:8px"><thead><tr><th>${t('Мишень')}</th><th>${t('Размер')}</th><th>${t('Листов')}</th><th></th></tr></thead><tbody>
        ${list.map(p => `<tr><td>${esc(p.name)}</td><td>${boardName(p.target)} — ${Math.round(p.plan.board_w_mm)}×${Math.round(p.plan.board_h_mm)} ${t('мм')}</td>
          <td class="v">${p.error ? `<span class="no">${esc(p.error)}</span>` : p.plan.pages}</td>
          <td style="width:1%">${p.error ? '' : `<a class="btn small" href="${pdf(p.id)}" download="target-${p.id}.pdf" aria-label="${esc(p.name)}: PDF">PDF</a>`}</td></tr>`).join('')}</tbody></table></div>`;
      floorAdvice(list.filter(p => p.id.startsWith('floor')).reduce((n, p) => n + p.plan.pages, 0));
    }).catch(e => toast(e.message, true));
  };
  // Большие мишени на пол занимают полсотни листов — об этом лучше узнать здесь.
  const floorAdvice = async sheets => {
    const same = set => kit.refs.length === 2 && set.every((b, i) => ['cols', 'rows', 'square_mm'].every(k => b[k] === kit.refs[i][k]));
    const swap = (text, square) => {
      $('#lFloor', box).innerHTML = `${text} <button class="linklike">${square === 60 ? t('Взять поменьше') : t('Вернуть большие')}</button>`;
      $('#lFloor button', box).onclick = () => save({ refs: FLOOR(square) }, t('Размеры сохранены'));
    };
    const show = same(FLOOR(100)) && paper !== 'single' ? 60 : same(FLOOR(60)) ? 100 : 0;
    $('#lFloor', box).classList.toggle('hidden', !show);
    if (show === 100) swap(t('Мишени на пол — поменьше, для домашнего принтера.'), 100);
    if (show === 60) {
      const small = await Promise.all(FLOOR(60).slice(0, axle ? 1 : 2).map(b => api(`/api/targets/plan?which=one&cols=${b.cols}&rows=${b.rows}&square=60&paper=${paper}`)));
      const n = { big: sheets, small: small.reduce((s, [p]) => s + p.plan.pages, 0) };
      swap(axle ? t('Мишень на пол займёт листов: {big}. Есть поменьше, с клеткой 60 мм, — листов: {small}, и точность почти та же.', n)
        : t('Мишени на пол займут листов: {big}. Есть поменьше, с клеткой 60 мм, — листов: {small}. Развал и схождение осей от этого почти не страдают, угол тяги выходит грубее примерно на 40 %.', n), 60);
    }
  };

  const fill = () => {
    const row = (id, name, b) => `<tr><td>${name}</td>${SIZE.map(f => `<td>${sizeInput(f, id, b, name)}</td>`).join('')}</tr>`;
    $('#lTargets', box).innerHTML =
      (kit.distinct ? WHEELS.map(w => row('lw' + w.key, w.name, kit.wheel_targets[w.key])).join('')
        : row('lwFL', t('На всех колёсах'), kit.wheel_targets.FL))
      + row('l0', t('Напольная передняя'), kit.refs[0]) + row('l1', t('Напольная задняя'), kit.refs[1]);
    $('#lKind', box).textContent = kit.distinct ? t('Одна мишень на все колёса') : t('Своя мишень у каждого колеса');
    $('#lMode', box).textContent = kit.distinct
      ? t('Мишени на колёсах разные — программа сама узнаёт колесо по мишени.')
      : t('Мишень одна, вы переставляете её с колеса на колесо. В живом режиме выбирайте на телефоне, какое колесо он видит.');
    plan();
  };
  const save = (patch, msg) => {
    const spun = Object.values(kit.wheels).some(w => w.clamped);
    return saveKit(patch).then(() => {
      fill();
      toast(spun ? `${msg}. ${t('Биение колёс для живого режима снимите заново.')}` : msg);
    }).catch(e => toast(e.message, true));
  };

  $('#lSave', box).onclick = () => {
    const refs = [readBoard(box, 'l0')], rear = readBoard(box, 'l1');
    // Пустая строка — второй мишени на полу нет; начатая — ошибка, её назовёт сервер.
    if (rear.cols || rear.rows || rear.square_mm) refs.push(rear);
    save(kit.distinct ? { wheel_targets: Object.fromEntries(WHEELS.map(w => [w.key, readBoard(box, 'lw' + w.key)])), refs }
      : { wheel_target: readBoard(box, 'lwFL'), refs }, t('Размеры сохранены'));
  };
  $('#lKind', box).onclick = () => save(kit.distinct ? { wheel_target: ONE } : { wheel_targets: kit.default_wheel_targets },
    kit.distinct ? t('Теперь на всех колёсах одна мишень') : t('Теперь у каждого колеса своя мишень'));
  $('#lPaper', box).value = paper;
  $('#lPaper', box).onchange = ev => { paper = ev.target.value; plan(); };
  $$('.sizes input', box).forEach(i => { i.onkeydown = ev => { if (ev.key === 'Enter') $('#lSave', box).click(); }; });
  fill();
}
