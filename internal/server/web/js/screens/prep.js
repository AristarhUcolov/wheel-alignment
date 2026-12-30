// Шаг 2: подготовка — то, без чего регулировать бессмысленно.
//
// У каждого пункта коротко «что сделать» и мелко «почему», у каждой группы —
// свой счётчик. Список собран под тип подвески и под выбранный способ замера.

import { state, on, saveJob, h, $, $$ } from '../state.js';
import { esc } from '../fmt.js';
import { t } from '../i18n.js';
import { go } from '../app.js';
import { setMethod } from './measure.js';
import { prefs } from '../prefs.js';
import { figure, tyreWearTable } from '../illus.js';

let root;

export function mount(el) {
  root = el;
  on('session', () => { if (state.screen === 'prep') render(); });
}

// Отметки — часть работы: хранит их программа, и новая машина начинается с
// чистого списка.
const checks = () => (state.session && state.session.checks) || {};
function setCheck(k, on) {
  saveJob({ checks: withCheck(checks(), k, on) });
}

function withCheck(all, k, on) {
  const c = Object.fromEntries(Object.entries(all).filter(([x]) => x !== k && !x.endsWith('|' + k)));
  if (on) c[k] = true;
  return c;
}

export function show() { render(); }

const method = () => prefs.method || 'manual';

const METHOD_NAME = () => ({ manual: t('Руками'), phone: t('Телефон на колесе'), optical: t('Камера и мишени'),
  printout: t('Распечатка со стенда'), sensor: t('Свой датчик'), demo: t('Демонстрация') });

// Что понадобится — под способ замера, выбранный на шаге «Замер».
function tools() {
  switch (method()) {
    case 'manual': return [
      prefs.toeBy === 'tape'
        ? ['m3', t('Рулетка или телескопическая линейка и мел'), t('Мелом ставят метки на обоих колёсах оси и меряют между ними.'), 'tape']
        : ['m1', t('Леска или струна, четыре подставки под неё, рулетка'), t('Струна натягивается вдоль борта на высоте центра колёс.'), 'strings'],
      prefs.camberBy === 'plumb'
        ? ['m4', t('Отвес и линейка с миллиметрами'), t('Гайка на нитке — тоже отвес.'), 'plumb']
        : ['m2', t('Угломер с точностью 0,1° и ровная планка на обод'), t('Планка ложится на закраины обода, не на шину.'), 'bar'],
    ];
    case 'phone': return [
      ['f1', t('Телефон и ровная планка на закраины обода'), t('Телефон прижимается к планке экраном наружу.'), 'bar'],
      ['f2', t('Компьютер и телефон в одной сети Wi-Fi'), t('Подойдёт и точка доступа на самом телефоне.')],
      ['f3', t('На Android-телефоне установлен Firefox'), t('Chrome и браузеры на его основе округляют датчик наклона: ошибка развала — до 0,5°. На iPhone хватит Safari.')],
    ];
    case 'optical': return [
      ['o1', t('Мишени напечатаны в масштабе 100 % и наклеены на ровный жёсткий лист'), t('Изогнутая бумага даёт ошибку больше, чем кривое крепление.')],
      ['o2', t('Штатив или опора для телефона и напольные мишени'), t('Мишень на колесе и мишень на полу должны быть в кадре.')],
    ];
    case 'sensor': return [
      ['d1', t('Датчик подключён и виден в строке состояния вверху'), ''],
    ];
  }
  return [];
}

// Группы: [ключ, название, пункты]; пункт — [ключ, что сделать, почему,
// рисунок]. Рисунок — ключ из illus.js или 'wear' для таблицы износа шин.
// Ключи не зависят от языка — отметки сохраняются и после переключения.
// Инструмент — сразу после безопасности: его собирают раньше всего.
function groups() {
  const ss = state.session || {};
  const fs = ss.front_suspension || { id: '', name: '', pre_checks: [] };
  const rs = ss.rear_suspension || { id: '', name: '', pre_checks: [] };
  // Одно только давление — это и так следующий пункт.
  const own = Object.keys((ss.spec && ss.spec.conditions) || {}).some(k => k !== 'pressure');
  const cond = own && ss.conditions ? [['cond', t('Условия по данным модели'), ss.conditions]] : [];
  const front = ss.scope !== 'rear', rear = ss.scope !== 'front';
  const heavy = ['truck', 'bus'].includes((ss.vehicle || {}).class);
  return [
    ['safety', t('Безопасность'), [
      ['s1', t('Ровная площадка, стояночный тормоз, упоры под колёсами'), ''],
      ['s2', t('Под машину — только на надёжных подставках'), t('Никогда не под домкратом.')],
    ]],
    ['tools:' + method(), t('Инструмент'), tools()],
    ['site', t('Площадка'), [
      ['p1', t('Все четыре колеса в одной плоскости'), t('Разница между пятнами контакта по гидроуровню — меньше 2 мм. Ямка 5 мм под одним колесом — это уже 0,2° ошибки развала.'), 'level'],
      ...(!front ? [] : [['p2', t('Поворотные круги под передними колёсами — для кастера'), t('Два листа жести со смазкой между ними тоже работают.'), 'turnplates'],
      ['p3', t('Для кастера — упор педали тормоза'), t('Колесо не должно прокатываться, пока поворачиваете руль, иначе кастер выйдет неверным.'), 'pedal']]),
    ]],
    ['tyres', t('Шины'), [
      ['w1', t('На одной оси — шины одной модели и размера, износ похожий'), t('Изношенная шина меньше в диаметре, и машину тянет в её сторону (методика ASE).')],
      ['w2', t('Осмотрен износ: края, середина, «пила», пятна'), t('Износ подсказывает, какой угол сбит и что изношено. Запишите — после регулировки будет с чем сравнить.'), 'wear'],
    ]],
    ['car', t('Автомобиль'), [
      ...cond,
      ['c1', t('Давление в шинах по норме и одинаковое слева и справа'), t('Разница 0,3 бар — до 0,1° разницы развала.')],
      ['c2', t('Загрузка — как требует спецификация'), t('Обычно: полный бак, запаска и инструмент на местах, без пассажиров.')],
      ['c3', t('Подвеска осажена'), t('Покачайте кузов и прокатите машину 3–5 м вперёд. Не толкайте вбок и не катите назад.'), 'settle'],
      ['c5', t('Высота кузова одинакова слева и справа'), t('Меряйте от центра колеса до кромки арки. Заметная разница — просевшая пружина: её меняют до регулировки, иначе углы выставятся под неё (Tesla, ASE).'), 'rideHeight'],
      ...(heavy ? [['c6', t('Пневмоподвеска: рабочее давление в системе и высота кузова по руководству'), t('От высоты зависят все углы. Western Star и Mack требуют проверить её до любой регулировки осей.')]] : []),
      ...(front ? [['c4', t('Руль строго прямо и зафиксирован'), t('Упор в сиденье или ремень; «прямо» — по метке на валу, а не по спицам. С усилителем руля ставьте его прямо при работающем двигателе.'), 'wheelLock']] : []),
    ]],
    ['front:' + fs.id, t('Передняя подвеска — {name}', { name: fs.name }), front ? (fs.pre_checks || []).map((c, i) => ['f' + i, ...split(c), illusFor(c)]) : []],
    ['rear:' + rs.id, t('Задняя подвеска — {name}', { name: rs.name }), rear ? (rs.pre_checks || []).map((c, i) => ['r' + i, ...split(c), illusFor(c)]) : []],
  ].filter(([g, , items]) => items.length || g.startsWith('tools:')); // способ замера выбирают в «Инструменте»
}

// Способ замера выбирают на шаге 3, а инструмент нужен уже здесь — выбор
// продублирован в группе «Инструмент».
function methodPick() {
  return `<label class="pmethod"><span>${t('Способ замера')}</span><select id="pMethod">${Object.entries(METHOD_NAME()).map(([id, name]) =>
    `<option value="${id}"${id === method() ? ' selected' : ''}>${esc(name)}</option>`).join('')}</select></label>`;
}

// Рисунок к проверке из каталога подвесок — по смыслу текста, на любом из
// двух языков: люфт шарниров и подшипников — качать колесо, рулевые тяги —
// качать руль.
function illusFor(text) {
  if (/наконечник|рулев\S* (тяг|механизм|рейк)|маятников|tie.rod|steering (linkage|gear|rack|box)|idler/i.test(text)) return 'dryPark';
  if (/шаров|шкворн|подшипник ступиц|ball.joint|kingpin|wheel bearing/i.test(text)) return 'play';
  return '';
}

// Длинную проверку из описания подвески — на «что сделать» и «почему»:
// по первому двоеточию или тире, если оно близко к началу.
function split(text) {
  for (const sep of [': ', ' — ']) {
    const i = text.indexOf(sep);
    if (i > 3 && i < 110) {
      const rest = text.slice(i + sep.length);
      return [text.slice(0, i), rest.charAt(0).toUpperCase() + rest.slice(1)];
    }
  }
  return [text, ''];
}

// Отметки принадлежат машине на стенде, а не записи в базе: уточнили
// поколение — проверенное остаётся проверенным.
const keyOf = (group, item) => group + '|' + item;

// В работах прежних версий перед ключом стоял номер записи в базе.
const checked = k => !!checks()[k] || Object.keys(checks()).some(x => x.endsWith('|' + k));

function counts(gs) {
  let total = 0, done = 0;
  const per = {};
  for (const [g, , items] of gs) {
    const d = items.filter(([k]) => checked(keyOf(g, k))).length;
    per[g] = [d, items.length];
    total += items.length;
    done += d;
  }
  return { total, done, per };
}

// Только счётчики, полоска и плашка «готово» — без перерисовки списка, иначе
// фокус с клавиатуры уходил бы в начало страницы после каждой отметки.
function progress(gs) {
  const { total, done, per } = counts(gs);
  const bar = $('.progress', root);
  bar.setAttribute('aria-valuenow', done);
  bar.firstElementChild.style.width = `${total ? (done / total * 100).toFixed(0) : 0}%`;
  $('#pCount', root).textContent = t('Выполнено {done} из {total}', { done, total });
  $$('[data-group]', root).forEach(sec => {
    const [d, n] = per[sec.dataset.group] || [0, 0];
    const full = d === n && n > 0;
    sec.querySelector('.gcount').classList.toggle('hidden', !n);
    sec.classList.toggle('done', full);
    sec.querySelector('.gcount').textContent = full ? '✓' : `${d}/${n}`;
  });
  $('#pReady', root).classList.toggle('hidden', !(total && done === total));
}

function render() {
  const gs = groups();
  const { total, done } = counts(gs);
  const ss = state.session || {};
  const fs = ss.front_suspension;

  root.innerHTML = `
    <div class="prep">
      <h1>${t('Подготовка')}</h1>
      <p class="lede">${t('Изношенную подвеску регулировать бесполезно: в статике выставите одно, в движении будет другое. Пройдите список — он составлен под тип подвески вашей машины и под способ замера.')}</p>
      <div class="prep-top">
        <div class="grow">
          <div class="progress" role="progressbar" aria-valuemin="0" aria-valuemax="${total}" aria-valuenow="${done}" aria-label="${esc(t('Подготовка'))}"><div style="width:${total ? (done / total * 100).toFixed(0) : 0}%"></div></div>
          <p class="muted" style="font-size:13px;margin:0" id="pCount">${t('Выполнено {done} из {total}', { done, total })}</p>
        </div>
        <div class="actions" style="margin:0">
          <button class="btn" id="pAll">${t('Отметить всё')}</button>
          <button class="btn" id="pNone">${t('Снять отметки')}</button>
        </div>
      </div>
      ${fs && fs.id && fs.id.includes('kingpin') ? `<div class="warn" style="margin:12px 0">
        <b>${t('Шкворневая подвеска.')}</b> ${t('Её чаще всего и отказываются регулировать — потому что без исправных шкворней регулировка не держится. Проверьте люфт шкворней и втулок, прошприцуйте шарниры. Если люфт есть — сначала ремонт.')}</div>` : ''}
      <div class="ok-box hidden" id="pReady" style="margin:12px 0;font-weight:600">✓ ${t('Всё готово — можно мерить.')}</div>
      <div class="prep-grid" id="pgroups"></div>
      <div class="actions">
        <button class="btn primary" id="pNext">${t('Далее: замер →')}</button>
      </div>
    </div>`;

  const box = $('#pgroups', root);
  for (const [g, title, items] of gs) {
    const sec = h(`<section class="panel pgroup" data-group="${esc(g)}"><h3><span>${esc(title)}</span><span class="gcount"></span></h3>${g.startsWith('tools:') ? methodPick() : ''}${g === 'tools:printout' ? `<p class="muted small">${t('Замер уже сделан на СТО. Готовить машину нужно, только если будете регулировать сами.')}</p>` : ''}<div class="checklist"></div></section>`);
    const list = sec.querySelector('.checklist');
    for (const [id, text, why, pic] of items) {
      const k = keyOf(g, id);
      const item = h(`<div class="chk-item"><label class="chk"><input type="checkbox"${checked(k) ? ' checked' : ''}><span><b>${esc(text)}</b>${why ? `<small>${esc(why)}</small>` : ''}</span></label></div>`);
      item.querySelector('input').onchange = e => {
        setCheck(k, e.target.checked);
        progress(gs);
      };
      // «Как это выглядит» — рисунок открывается под пунктом, не уводя со
      // страницы. Кнопка — вне подписи: щелчок по ней не ставит галочку.
      if (pic) {
        const btn = h(`<button class="how-btn" aria-expanded="false">${t('Как это выглядит')}</button>`);
        const box = h(`<div class="how-box hidden"></div>`);
        btn.onclick = () => {
          const open = box.classList.toggle('hidden') === false;
          btn.setAttribute('aria-expanded', open ? 'true' : 'false');
          if (open && !box.innerHTML) box.innerHTML = pic === 'wear' ? tyreWearTable() : figure(pic, { small: true });
        };
        item.append(btn, box);
      }
      list.append(item);
    }
    box.append(sec);
  }
  progress(gs);
  const pm = $('#pMethod', root);
  if (pm) pm.onchange = () => { setMethod(pm.value); render(); $('#pMethod', root).focus(); };
  $('#pNext', root).onclick = () => go('measure');
  const setAll = on => {
    let c = checks();
    for (const [g, , items] of gs) for (const [id] of items) c = withCheck(c, keyOf(g, id), on);
    saveJob({ checks: c });
    render();
    $(on ? '#pAll' : '#pNone', root).focus();
  };
  $('#pAll', root).onclick = () => setAll(true);
  $('#pNone', root).onclick = () => setAll(false);
}
