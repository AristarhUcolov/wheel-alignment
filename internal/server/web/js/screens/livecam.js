// Живой режим: телефон на штативе смотрит на колесо и мишень на полу и шлёт
// кадры по Wi-Fi; каждый кадр обновляет угол на экране регулировки. Здесь —
// порядок работы и состояние: какая камера откалибрована, у каких колёс учтено
// биение, какие колёса уже видны.

import { toast, h, put, $, $$ } from '../state.js';
import { wheelsOf, esc, fmtDM } from '../fmt.js';
import { t } from '../i18n.js';
import { openPhone } from '../app.js';
import { kit, loadKit, saveKit } from '../boards.js';

export function livecam(box, axle) {
  const wheels = wheelsOf(axle);
  box.append(h(`<div>
    <div class="note">${t('Как на профессиональном 3D-стенде: сначала один раз учитывается биение каждого колеса, потом телефон на штативе смотрит на колесо — и развал со схождением меняются на экране регулировки 3–4 раза в секунду, пока вы крутите тягу.')}</div>
    <ol class="steps" style="margin-top:12px">
      <li><b>${t('Напечатайте мишени')}</b><div>${t('На каждом колесе своя мишень: программа сама узнаёт, какое колесо видит. Наклейте их на жёсткий ровный лист.')} <button class="linklike" data-tab="targets">${t('Печать и размеры')}</button></div></li>
      <li><b>${t('Подключите телефон по Wi-Fi')}</b><div>${t('Отсканируйте код и на телефоне нажмите «Телефон как камера».')} <button class="linklike" id="lPhone">${t('Показать код')}</button></div></li>
      <li><b>${t('Калибровка камеры')}</b><div>${t('Один раз для телефона. Показывайте ему мишень с колеса под разными углами и в разных частях кадра, пока полоска не заполнится. Телефон держите горизонтально — и так же потом при замере.')}</div></li>
      <li><b>${t('Биение каждого колеса')}</b><div>${t('Вывесите колесо, режим «Биение», и медленно проверните колесо рукой на четверть оборота и больше. Мишень на колесе и мишень на полу должны быть в кадре.')}</div></li>
      ${axle ? `<li><b>${t('Замер')}</b><div>${t('Хватит одной мишени на полу: положите её посередине, чтобы она была видна и слева, и справа, и не двигайте. Покажите камере по очереди оба колеса — после этого появится сумма схождения оси. Дальше ставьте телефон у колеса, которое регулируете.')}</div></li>`
    : `<li><b>${t('Связь напольных мишеней')}</b><div>${t('Если мишеней на полу две — в режиме «Замер» снимите с поднятых рук два-три кадра, где видны обе.')}</div></li>
      <li><b>${t('Замер')}</b><div>${t('Машина стоит на месте. Покажите камере по очереди все четыре колеса — после этого появится схождение. Дальше ставьте телефон у колеса, которое регулируете.')}</div></li>`}
      ${axle === 'rear' ? '' : `<li><b>${t('Кастер')}</b><div>${t('Передние колёса на поворотных кругах, педаль тормоза зажата упором. Режим «Кастер камерой»: медленно поверните руль на 15–20° в одну сторону, потом в другую.')}</div></li>`}
    </ol>

    <h3>${t('Колёса')}</h3>
    <p class="muted small" id="lMode"></p>
    <div id="lWheels"></div>
    <div class="actions"><button class="btn danger" id="lReset">${t('Начать заново (другая машина)')}</button></div>
    <h3>${t('Камеры')}</h3>
    <div id="lCams"></div>
  </div>`));

  const draw = () => {
    $('#lMode', box).textContent = kit.distinct ? '' : t('На всех колёсах одна и та же мишень — на телефоне выбирайте, какое колесо он видит.');
    const rows = wheels.map(w => {
      const x = kit.wheels[w.key] || {};
      const spin = x.clamped ? `<span class="yes">${t('учтено, перекос {v}°', { v: x.runout_deg.toFixed(1) })}</span>`
        : x.spin_deg ? t('проворот {v}°', { v: Math.round(x.spin_deg) }) : `<span class="no">${t('нужно')}</span>`;
      const seen = x.seen_ago_s === undefined ? '—'
        : x.seen_ago_s < 3 ? `<span class="yes">${t('сейчас')}</span>` : t('{s} с назад', { s: Math.round(x.seen_ago_s) });
      const caster = x.caster === undefined ? '—' : `${fmtDM(x.caster)}<br><span class="dim" style="font-size:12px">SAI ${fmtDM(x.sai)}</span>`;
      return `<tr><td>${w.name}</td><td>${spin}</td><td>${seen}</td><td class="v">${x.camber === undefined ? '—' : fmtDM(x.camber)}</td>${axle === 'rear' ? '' : `<td class="v">${w.front ? caster : ''}</td>`}</tr>`;
    }).join('');
    put($('#lWheels', box), `<div class="scroll-x"><table class="params"><thead><tr><th>${t('Колесо')}</th><th>${t('Биение')}</th><th>${t('Видно')}</th><th>${t('Развал')}</th>${axle === 'rear' ? '' : `<th>${t('Кастер')}</th>`}</tr></thead><tbody>${rows}</tbody></table></div>
      ${kit.refs.length > 1 && !axle ? `<p class="muted small">${kit.linked.length > 1 ? t('Напольные мишени связаны.') : t('Напольные мишени ещё не связаны: нужен кадр, где видны обе.')}</p>` : ''}`);
    put($('#lCams', box), kit.cameras.length
      ? `<table class="params"><tbody>${kit.cameras.map(c => `<tr><td>${esc(c.name)}</td><td>${esc(c.size)}</td>
          <td class="v">${t('СКО {v} пикс', { v: c.rms_px.toFixed(2) })}</td>
          <td style="width:1%"><button class="btn small" data-forget-cam="${esc(c.id)}">${t('Забыть')}</button></td></tr>`).join('')}</tbody></table>`
      : `<p class="muted">${t('Пока ни одной: откалибруйте камеру телефона в режиме «Калибровка камеры».')}</p>`);
    $$('[data-forget-cam]', box).forEach(b => b.onclick = () => post({ forget_camera: b.dataset.forgetCam }));
  };
  const post = body => saveKit(body).then(draw).catch(e => toast(e.message, true));

  $('#lPhone', box).onclick = openPhone;
  $('#lReset', box).onclick = () => {
    if (confirm(t('Забыть биение колёс, связь мишеней и увиденные колёса? Калибровка камер сохранится.'))) post({ reset: true });
  };
  draw();
  const own = box.firstElementChild;
  const poll = setInterval(() => {
    if (!own.isConnected) clearInterval(poll);
    else if (document.visibilityState === 'visible') loadKit().then(() => { if (own.isConnected) draw(); }).catch(() => {});
  }, 1500);
}
