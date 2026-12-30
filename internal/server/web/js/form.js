// Отправка набранного в формах. Число уходит, когда человек перестал печатать,
// а не на каждой цифре. Запросы идут по одному и в порядке набора: последнее
// число не может прийти в программу раньше предыдущего.

import { on, onFlush } from './state.js';

const WAIT = 350;
const waiting = new Map(); // ключ → { timer, run }
let queue = Promise.resolve();

// run сообщает о своих ошибках сам. Ключ — что отправляется: новое число того
// же колеса заменяет ещё не ушедшее.
export function later(key, run) {
  const p = waiting.get(key);
  if (p) clearTimeout(p.timer);
  waiting.set(key, { run, timer: setTimeout(() => sendNow(key), WAIT) });
}

export function sendNow(key) {
  const p = waiting.get(key);
  if (p) {
    waiting.delete(key);
    clearTimeout(p.timer);
    queue = queue.then(p.run).catch(e => console.error(key, e));
  }
  return queue;
}

export async function flushForm() {
  for (const k of [...waiting.keys()]) sendNow(k);
  await queue;
}

// Снимок и смена машины ждут последнюю цифру — а набранное для прежней машины
// не должно уйти к новой.
onFlush(flushForm);
on('job', () => {
  for (const p of waiting.values()) clearTimeout(p.timer);
  waiting.clear();
});
