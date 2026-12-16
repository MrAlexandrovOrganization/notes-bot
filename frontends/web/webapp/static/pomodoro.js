import { initial, restore, transition, duration, remaining, formatTime } from "./pomodoro-state.mjs";

const storageKey = "notes.pomodoro.v1";
const names = { focus: "Фокус", short: "Короткий перерыв", long: "Длинный перерыв" };
const dialog = document.getElementById("pomodoro");
const chip = document.getElementById("pomodoro-chip");
const notice = document.getElementById("pomodoro-notice");
const find = (selector) => dialog.querySelector(selector);
const primary = find("[data-primary]");
const details = find("details");
const form = find("form");
const segments = find(".pomodoro-cycle");
const notifications = find("[data-notifications] input");
const canNotify = "Notification" in window && typeof Notification.requestPermission === "function";
let state = initial();
let timer;
let persistent = true;

function read() {
  if (!persistent) return state;
  try {
    return restore(JSON.parse(localStorage.getItem(storageKey)));
  } catch (error) {
    if (error instanceof SyntaxError) return initial();
    persistent = false;
    return state;
  }
}

function completion() {
  if (state.auto && state.deadline) return names[state.phase] + " · " + state.minutes[state.phase] + " мин";
  if (state.phase === "focus") return "Перерыв окончен. Пора за работу.";
  return "Рабочих интервалов · " + state.count + " из " + state.cycle + ". " + names[state.phase] + ".";
}

function notify() {
  if (!state.notifications || !canNotify || Notification.permission !== "granted") return;
  try {
    const message = new Notification("Помодоро · Notes", { body: completion(), tag: storageKey });
    message.onclick = () => {
      window.focus();
      openTimer();
      message.close();
    };
  } catch {
    // Some mobile browsers only support notifications from a service worker.
    find("[data-notifications]").hidden = true;
    find("[data-denied]").hidden = false;
  }
}

// Only repaint the countdown on a tick. Sleep and throttled tabs cannot extend the interval.
function tick() {
  clearTimeout(timer);
  const ms = remaining(state, Date.now());
  if (!ms) {
    update();
    return;
  }
  const time = formatTime(ms);
  find("[data-time]").textContent = time;
  const ring = find("[data-ring]");
  ring.setAttribute("stroke-dashoffset", 100 * ms / duration(state));
  ring.setAttribute("visibility", ms === duration(state) ? "hidden" : "visible");
  chip.querySelector("span").textContent = (state.paused ? "Пауза " : "") + time;
  chip.setAttribute("aria-label", "Помодоро · " + names[state.phase] + " · " + chip.textContent.trim());
  if (state.deadline) timer = setTimeout(tick, ms % 1000 || 1000);
}

function render() {
  const started = Boolean(state.deadline || state.paused);
  chip.hidden = !started;
  primary.textContent = state.deadline ? "Пауза" : state.paused ? "Продолжить" : "Начать";
  find("[data-reset]").hidden = !started;
  find("[data-skip]").hidden = state.phase === "focus";
  find("[data-phase]").textContent = names[state.phase];
  find("[data-status]").textContent = state.paused ? "На паузе" : state.auto ? "Автопереход" : state.deadline ? "Идёт отсчёт" : "До старта";
  find("[data-cycle]").textContent = "Рабочих интервалов · " + state.count + " из " + state.cycle;
  if (segments.childElementCount !== state.cycle) {
    segments.replaceChildren(...Array.from({ length: state.cycle }, () => document.createElement("span")));
  }
  Array.from(segments.children).forEach((segment, i) => segment.classList.toggle("complete", i < state.count));
  notice.hidden = !state.notice || dialog.open;
  notice.querySelector("[data-pomodoro-open]").textContent = state.notice ? completion() : "";
  find("[data-completion]").hidden = !state.notice;
  find("[data-completion]").textContent = state.notice ? completion() : "";
  find("[data-volatile]").hidden = persistent;
  details.hidden = started;
  if (started) details.open = false;
  if (!details.open) {
    for (const key of Object.keys(names)) form.elements[key].value = state.minutes[key];
    form.elements.cycle.value = state.cycle;
    form.elements.auto.checked = state.auto;
  }
  find("[data-durations]").textContent = Object.keys(names).map((key) => state.minutes[key]).join(" / ") + " мин";
  const denied = canNotify && Notification.permission === "denied";
  find("[data-notifications]").hidden = !canNotify || denied;
  find("[data-denied]").hidden = !denied;
  notifications.checked = canNotify && Notification.permission === "granted" && state.notifications;
  tick();
}

// Re-read under a per-origin lock, so only one tab commits the transition and sends an alert.
function update(action, value) {
  const previous = state;
  const apply = () => {
    const current = read();
    const now = Date.now();
    const expired = current.deadline && now >= current.deadline;
    const stale = current.phase !== previous.phase || current.deadline !== previous.deadline || current.paused !== previous.paused;
    state = transition(current, now, stale ? undefined : action, value);
    if (persistent && state !== current) {
      try {
        localStorage.setItem(storageKey, JSON.stringify(state));
      } catch {
        persistent = false;
      }
    }
    render();
    if (expired) notify();
  };
  if (navigator.locks) return navigator.locks.request(storageKey, apply);
  apply();
}

function openTimer() {
  document.querySelector(".notes-tools").open = false;
  if (!dialog.open) dialog.showModal();
  update();
}

function configure(start) {
  if (!form.reportValidity()) return;
  const minutes = Object.fromEntries(Object.keys(names).map((key) => [key, form.elements[key].valueAsNumber]));
  const cycle = form.elements.cycle.valueAsNumber;
  const auto = form.elements.auto.checked;
  details.open = false;
  update("configure", { cycle, minutes, auto, start });
}

document.getElementById("pomodoro-menu").hidden = false;
document.querySelectorAll("[data-pomodoro-open]").forEach((button) => button.addEventListener("click", openTimer));
find("[data-close]").onclick = () => dialog.close();
dialog.onclose = () => {
  details.open = false;
  update(state.notice ? "dismiss" : undefined);
};
primary.onclick = () => {
  if (details.open) return configure(true);
  update(state.deadline ? "pause" : "start");
};
find("[data-reset]").onclick = () => update("reset");
find("[data-skip]").onclick = () => update("skip");
notice.querySelector("[data-dismiss]").onclick = () => update("dismiss");
form.onsubmit = (event) => {
  event.preventDefault();
  configure(false);
};
notifications.onchange = async () => {
  let enabled = notifications.checked;
  if (enabled && Notification.permission !== "granted") {
    try {
      enabled = (await Notification.requestPermission()) === "granted";
    } catch {
      enabled = false;
    }
  }
  update("notifications", enabled);
};
window.addEventListener("storage", (event) => {
  if (event.key === storageKey || event.key === null) update();
});
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) update();
});
window.addEventListener("pageshow", () => update());
update();
