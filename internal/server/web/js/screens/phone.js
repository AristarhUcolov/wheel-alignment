// Телефон как беспроводной датчик: включение доступа по Wi-Fi, адрес и
// QR-код для подключения, список подключённых телефонов.
//
// Доступ, включённый однажды, программа помнит: после перезапуска он
// включается сам, адрес и код остаются прежними, и телефон с открытой
// страницей подключается снова без сканирования.
//
// Панель может быть открыта сразу в двух местах — на шаге «Замер» и в окне
// «Подключить телефон», — поэтому у каждой свои состояние и опрос.

import { api, toast, h, $ } from '../state.js';
import { esc, fmtDM, fmtAge, WHEELS } from '../fmt.js';
import { t } from '../i18n.js';

// render рисует панель в body. autoEnable — включить доступ сразу: человек уже
// нажал «Подключить телефон», второй раз нажимать «Разрешить» незачем.
export function render(body, { autoEnable = false } = {}) {
  const p = new PhonePanel(body);
  p.start(autoEnable);
  return p;
}

export function update() { /* обновляется опросом */ }

function wheelName(k) { const w = WHEELS.find(x => x.key === k); return w ? w.name : t('колесо не выбрано'); }

// Отчего телефон не открывает страницу — по порядку, как это обычно бывает.
const CANT_OPEN = () => `<details class="ph-help"><summary>${t('Страница на телефоне не открывается?')}</summary><ol class="plain">
  <li>${t('Телефон — в той же сети Wi-Fi, что и компьютер? Мобильный интернет и VPN на телефоне на время выключите.')}</li>
  <li>${t('Windows считает новую сеть «Общедоступной» и не пускает к компьютеру соседние устройства. «Параметры» → «Сеть и Интернет» → свойства подключения → «Частная сеть».')}</li>
  <li>${t('На вопрос брандмауэра ответили «Отмена»? «Безопасность Windows» → «Брандмауэр и защита сети» → «Разрешить работу с приложением через брандмауэр» — отметьте wheelalign.')}</li>
  <li>${t('Гостевой Wi-Fi не пускает устройства друг к другу. Включите на телефоне точку доступа и подключите к ней компьютер.')}</li>
</ol></details>`;

// Что делать на телефоне, когда код отсканирован.
const STEPS = () => `
  <ol class="plain" style="padding-left:20px;margin-top:10px">
    <li>${t('Браузер телефона предупредит «подключение не защищено» — сертификат сделан этой программой, а не удостоверяющим центром. Нажмите «Дополнительно» → «Перейти на сайт», а в Firefox — «Дополнительно» → «Принять риск и продолжить».')}</li>
    <li>${t('Android: страница открылась в Chrome — нажмите на ней «Открыть в Firefox». Chrome округляет датчик наклона, и развал вышел бы с ошибкой до 0,5°.')}</li>
    <li>${t('На телефоне выберите колесо и нажмите «Включить датчики».')}</li>
    <li>${t('Вкладка «Развал»: один раз пройдите «Подготовку телефона» — калибровку телефона и крепления, около двух минут.')}</li>
    <li>${t('Обойдите машину: прижали телефон к планке на ободе, дождались сигнала — он сам записал развал и назвал следующее колесо. Кастер — на вкладке «Кастер».')}</li>
    <li>${t('Обошли — оставьте телефон на колесе, которое регулируете: стрелка на экране пойдёт за ключом.')}</li>
  </ol>
  <p class="muted" style="font-size:12.5px">${t('Адрес не меняется между запусками программы: можно добавить страницу на главный экран телефона, и в следующий раз она подключится сама.')}</p>`;

class PhonePanel {
  constructor(body) {
    this.host = h(`<div class="panel phone-panel"><div class="ph-body"><span class="spin"></span> ${t('Загрузка…')}</div></div>`);
    this.box = $('.ph-body', this.host);
    this.info = null;
    this.url = ''; // адрес, который выбрал человек; пусто — самый вероятный
    this.shownAt = 0; // когда на экране появился код
    // Опрос каждые 1,5 с перерисовывает только список телефонов, и то если
    // он изменился: адрес и QR-код остаются на месте — их можно выделить и
    // скопировать, а фокус клавиатуры не сбрасывается.
    this.drawnHead = '';
    this.drawnDevs = '';
    body.append(this.host);
  }

  alive() { return document.body.contains(this.host); }

  async start(autoEnable) {
    await this.refresh();
    if (autoEnable && this.info && !this.info.enabled && this.alive()) await this.setEnabled(true);
    this.poll = setInterval(() => { if (this.alive()) this.refresh(); else clearInterval(this.poll); }, 1500);
  }

  async refresh() {
    try { this.info = await api('/api/phone'); } catch (e) {
      this.box.innerHTML = `<div class="danger-box">${esc(e.message)}</div>`;
      this.drawnHead = '';
      return;
    }
    this.draw();
  }

  async post(body) {
    try { this.info = await api('/api/phone', { method: 'POST', body }); this.draw(); return true; } catch (e) { toast(e.message, true); return false; }
  }

  forget(id, name) {
    if (!confirm(t('Отключить «{name}»? Его показания уйдут с экрана регулировки, а подключиться снова он сможет, только если вы разрешите.', { name }))) return;
    this.post({ forget: id });
  }

  async setEnabled(on) {
    if (await this.post({ enable: on }) && on) toast(t('Доступ по Wi-Fi включён. Если Windows спросит про брандмауэр — разрешите доступ в частных сетях.'));
  }

  async newKey() {
    if (!confirm(t('Сменить ключ в адресе? Все подключённые телефоны отключатся, и каждому нужно будет отсканировать новый код.'))) return;
    this.drawnHead = '';
    if (await this.post({ new_key: true })) toast(t('Ключ сменён — отсканируйте новый код на каждом телефоне.'));
  }

  draw() {
    const box = this.box, info = this.info;
    if (!info) return;
    const nets = info.addresses || [], net = nets.find(a => a.url === this.url) || nets[0];
    const head = JSON.stringify([info.enabled, nets.map(a => [a.url, a.net]), net && net.url]);
    if (head === this.drawnHead) { if (info.enabled) this.drawDevices(); return; }
    this.drawnHead = head;
    this.drawnDevs = '';
    const helped = ($('.ph-help', box) || {}).open;
    this.shownAt = net ? Date.now() : 0;
    if (!info.enabled) {
      box.innerHTML = `
        <h2 style="margin-top:0">${t('Телефон как датчик развала и кастера')}</h2>
        <p>${t('Телефон прикладывается к ободу через ровную планку и по Wi-Fi передаёт развал в реальном времени — стрелки на экране двигаются, пока вы крутите регулировку. С поворотными кругами он же меряет кастер: гироскоп сам определяет угол поворота колеса, программа ведёт по шагам.')}</p>
        <div class="caps-list">
          <div class="cap yes"><i aria-hidden="true">✓</i> <b>${t('Развал')}</b> — ${t('вживую: телефон на планке, прижатой к ободу.')}</div>
          <div class="cap yes"><i aria-hidden="true">✓</i> <b>${t('Кастер')}</b> — ${t('на передних колёсах, с поворотными кругами: угол поворота телефон меряет гироскопом.')}</div>
          <div class="cap no"><i aria-hidden="true">✕</i> <b>${t('Схождение')}</b> — ${t('телефон на колесе его не меряет. Мерьте рулеткой или струной (способ «Руками») или этим же телефоном как камерой с мишенями («Камера и мишени»).')}</div>
        </div>
        <ul class="plain">
          <li>${t('Подойдёт любой смартфон, приложение ставить не нужно. Браузер: на iPhone — Safari, на Android — Firefox.')}</li>
          <li>${t('Почему не Chrome: он и браузеры на его основе округляют датчик наклона, и развал выходит с ошибкой до 0,5°. Страница это заметит и поможет открыть себя в Firefox.')}</li>
          <li>${t('Телефон и этот компьютер — в одной сети Wi-Fi (подойдёт точка доступа на самом телефоне).')}</li>
          <li>${t('Два телефона — два колеса сразу, четыре — все четыре.')}</li>
        </ul>
        <div class="actions"><button class="btn primary big" data-ph="on">${t('Разрешить подключение по Wi-Fi')}</button></div>
        <p class="muted" style="font-size:12.5px">${t('Включает защищённый адрес в локальной сети с ключом. Программа запомнит это: после перезапуска доступ включится сам, и телефоны подключатся снова без нового кода. Выключите, когда телефоны больше не нужны.')}</p>`;
      $('[data-ph="on"]', box).onclick = () => this.setEnabled(true);
      return;
    }

    box.innerHTML = `
      <div class="row" style="gap:22px;align-items:flex-start">
        ${net ? `<div class="qr">${net.qr_svg}</div>` : ''}
        <div class="grow">
          ${net ? `<h2 style="margin-top:0">${t('Отсканируйте код камерой телефона')}</h2>
          <p>${t('Или наберите адрес в браузере телефона:')}</p>
          <div class="note" style="font:600 17px var(--num);margin:6px 0;user-select:all;word-break:break-all">${esc(net.url)}</div>
          ${nets.length > 1 ? `<p style="margin:12px 0 6px">${t('Этот компьютер сразу в нескольких сетях. Выберите ту, в которой телефон:')}</p>
          <div class="seg" role="group" aria-label="${t('Сеть')}">${nets.map(a => `<button data-net="${esc(a.url)}" aria-pressed="${a === net}">${esc(a.net)}</button>`).join('')}</div>` : ''}
          ${CANT_OPEN()}`
          : `<h2 style="margin-top:0">${t('Компьютер не подключён к сети')}</h2>
          <div class="danger-box">${t('Подключите его к Wi-Fi, в котором телефон, или к точке доступа самого телефона — код появится здесь сам.')}</div>`}
          ${net ? STEPS() : ''}
        </div>
      </div>
      <div class="ph-devs"></div>
      <div class="warn" style="margin-top:14px"><b>${t('Точность.')}</b> ${t('После калибровки телефон даёт развал с точностью около 0,1° — если страница открыта в Firefox или Safari, а планка ровная и прижата к закраинам обода, а не к резине. Сверьте один раз с известным углом (например, уровнем на ровной стене), прежде чем доверять регулировку.')}</div>
      <div class="actions">
        <button class="btn danger" data-ph="off">${t('Выключить доступ по Wi-Fi')}</button>
        <button class="btn" data-ph="key" title="${esc(t('Если код видел кто-то посторонний'))}">${t('Сменить ключ')}</button>
      </div>`;
    const help = $('.ph-help', box);
    if (help && helped) help.open = true;
    $('[data-ph="off"]', box).onclick = () => this.setEnabled(false);
    $('[data-ph="key"]', box).onclick = () => this.newKey();
    box.querySelectorAll('[data-net]').forEach(b => b.onclick = () => {
      this.url = b.dataset.net;
      this.draw();
      const now = $('.seg [aria-pressed="true"]', box); // нарисовано заново — фокус клавиатуры вернуть
      if (now) now.focus();
    });
    this.drawDevices();
  }

  drawDevices() {
    const el = $('.ph-devs', this.box);
    if (!el) return;
    const info = this.info;
    // Те, что на связи, — первыми: вчерашние телефоны в списке остаются.
    const devs = (info.devices || []).sort((a, b) => Number(b.online) - Number(a.online));
    // Код на экране уже минуту, а телефона нет: видимо, страница не открылась.
    const help = $('.ph-help', this.box);
    if (help && this.shownAt && Date.now() - this.shownAt > 60000) {
      this.shownAt = 0;
      if (!devs.some(d => d.online)) help.open = true;
    }
    const html = `
      <h3>${t('Подключённые телефоны')}</h3>
      ${devs.length ? `<table class="params"><thead><tr><th>${t('Телефон')}</th><th>${t('Колесо')}</th><th>${t('Калибровка')}</th><th>${t('Развал')}</th><th>${t('Что делает')}</th><th></th></tr></thead><tbody>
        ${devs.map(d => `<tr data-id="${esc(d.id)}">
          <td>${esc(d.name)}<br><span class="dim" style="font-size:12px" data-v="link"></span></td>
          <td>${esc(wheelName(d.wheel))}</td>
          <td>${d.calibrated ? `<span class="yes">✓ ${t('готов')}</span>` : `<span class="no">✕ ${t('нужна')}</span>`}${d.check === 'ok' ? `<br><span class="yes" style="font-size:12px">✓ ${t('точность проверена')}</span>` : d.check === 'fail' ? `<br><span class="no" style="font-size:12px">✕ ${t('проверка не пройдена — откалибруйте заново')}</span>` : ''}</td>
          <td class="v"><span data-v="camber"></span>${d.rough ? `<br><span class="no rough-note">${t('грубо, ±0,5°: откройте страницу на телефоне в Firefox')}</span>` : ''}</td>
          <td data-v="prompt"></td>
          <td><button class="btn small" data-forget="${esc(d.id)}" data-name="${esc(d.name)}" title="${esc(t('Отключить этот телефон'))}">${t('Отключить')}</button></td></tr>`).join('')}
      </tbody></table>` : `<p class="muted">${t('Пока ни одного. Откройте адрес на телефоне.')}</p>`}
      ${(info.blocked || []).length ? `<h3>${t('Отключённые')}</h3>
        <p class="muted" style="font-size:13px">${t('Эти телефоны не смогут присылать показания, пока вы их не разрешите или не смените ключ.')}</p>
        <table class="params"><tbody>${info.blocked.map(d => `<tr><td>${esc(d.name)}</td>
          <td style="width:1%"><button class="btn small" data-allow="${esc(d.id)}">${t('Разрешить снова')}</button></td></tr>`).join('')}</tbody></table>` : ''}`;
    if (html !== this.drawnDevs) {
      this.drawnDevs = html;
      el.innerHTML = html;
      el.querySelectorAll('[data-forget]').forEach(b => b.onclick = () => this.forget(b.dataset.forget, b.dataset.name));
      el.querySelectorAll('[data-allow]').forEach(b => b.onclick = () => this.post({ allow: b.dataset.allow }));
    }
    // Это меняется всё время — пишем на место: кнопка рядом не должна
    // пересоздаваться под пальцем. У телефона без связи показания нет: то, что
    // он видел последним, давно не так.
    for (const d of devs) {
      const now = {
        link: d.online ? t('на связи') : t('нет связи, был {age}', { age: fmtAge(d.age_s) }),
        camber: !d.online || d.camber === null || d.camber === undefined ? '—' : (d.rough ? '≈ ' : '') + fmtDM(d.camber),
        prompt: d.online ? d.prompt || '' : '',
      };
      for (const [k, v] of Object.entries(now)) {
        const cell = el.querySelector(`[data-id="${d.id}"] [data-v="${k}"]`);
        if (cell && cell.textContent !== v) cell.textContent = v;
      }
    }
  }
}
