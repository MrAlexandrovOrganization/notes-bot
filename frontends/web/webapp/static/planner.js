"use strict";
(() => {
  const $ = id => document.getElementById("pl-" + id);
  const day = 86400, quarter = 900;
  const iso = t => new Date(t * 1000).toISOString();
  const date = t => iso(t).slice(0, 10);
  const clock = t => iso(t).slice(11, 16);
  const local = t => iso(t).slice(0, 16);
  const seconds = value => Date.parse(value + "Z") / 1000;
  const now = () => Math.floor(Date.now() / 1000) + shift;
  const midnight = value => seconds(value + "T00:00");
  // Keep the palette and Unicode scalar hash in sync with CalendarTint in Notes.
  const categories = ["Личное", "Работа", "Спорт", "Учёба", "Здоровье", "Отдых"];
  const colors = ["#ba9be7", "#88b5fa", "#6dd1b6", "#f4ca68", "#fa9287", "#66c6d3"];
  function color(name) {
    if (!name) return colors[0];
    const index = categories.indexOf(name);
    if (index >= 0) return colors[index];
    let hash = 0;
    for (const c of name) hash = (hash * 31 + c.codePointAt(0)) % colors.length;
    return colors[hash];
  }
  function append(parent, tag, className, text = "") {
    const node = document.createElement(tag);
    node.className = className;
    node.textContent = text;
    parent.append(node);
    return node;
  }
  const params = new URLSearchParams(location.search);
  const journal = location.pathname === "/calendar" || params.get("entry") === "journal";
  const journalLink = $("journal");
  function journalURL(key) {
    if (journalLink.dataset.embedded === "true") return "/automations/planner/journal?date=" + key;
    const [year, month, day] = key.split("-");
    const name = ["Jan","Feb","Mar","Apr","May","Jun","Jul","Aug","Sep","Oct","Nov","Dec"][Number(month)-1];
    return "/day?date=" + day + "-" + name + "-" + year;
  }
  let noteDays = new Set();
  let selected = "";
  let shift = 0, events = [], tasks = [], current, busy = false;
  let alarms = [], completed = [], draftID, pinch = null, historyUnavailable = false;
  const showEvents = () => $("events-on").checked;
  const showAlarms = () => $("alarms-on").checked;
  const showDone = () => $("done-on").checked;
  const dayLabel = t => new Date(t * 1000).toLocaleDateString("ru", {
    day: "numeric", month: "short", timeZone: "UTC"
  });
  const stamp = t => dayLabel(t) + ", " + clock(t);
  const durationLabel = seconds => {
    const mins = Math.round(seconds / 60);
    return [mins >= 60 ? Math.floor(mins / 60) + " ч" : "", mins % 60 ? mins % 60 + " мин" : ""].filter(Boolean).join(" ");
  };
  let days = journal ? 0 : matchMedia("(min-width: 830px)").matches ? 7 : 1;
  let requestID = 0;
  const grid = $("grid"), scroll = $("scroll"), dialog = $("dialog");

  const preference = key => {
    try { return localStorage.getItem("planner." + key); } catch { return null; }
  };
  function remember(key, value) {
    try { localStorage.setItem("planner." + key, value); } catch { /* Storage is optional in embedded browsers. */ }
  }
  const baseHeight = 64;
  let zoom = 100;
  function scale(value, y = scroll.clientHeight / 2) {
    const next = Math.min(300, Math.max(50, Math.round(value)));
    const header = grid.firstChild?.offsetHeight || 0;
    const anchor = Math.max(0, y - header);
    const top = (scroll.scrollTop + anchor) * next / zoom - anchor;
    zoom = next;
    grid.style.setProperty("--hour", (baseHeight * zoom / 100) + "px");
    if (days && selected) {
      for (const column of grid.querySelectorAll(".pl-column")) {
        column.querySelectorAll(".pl-alarm").forEach(node => node.remove());
        renderSignals(column, Number(column.dataset.start));
      }
      scroll.scrollTop = top;
    }
  }
  function changeZoom(value, y) {
    scale(value, y);
    remember("scale", zoom);
  }
  scale(Number(preference("scale")) || 65);
  scroll.addEventListener("wheel", e => {
    if (!days || !e.ctrlKey) return;
    e.preventDefault();
    const delta = Math.sign(e.deltaY) * Math.max(1, Math.abs(e.deltaY));
    changeZoom(zoom - Math.sign(delta) * Math.max(1, Math.abs(zoom * delta * .006)), e.clientY - scroll.getBoundingClientRect().top);
  }, {passive:false});
  // Desktop Safari reports trackpad pinch through gesture events.
  let gestureZoom = 0;
  scroll.addEventListener("gesturestart", e => {
    if (!days || pinch) return;
    e.preventDefault();
    gestureZoom = zoom;
  });
  scroll.addEventListener("gesturechange", e => {
    if (!gestureZoom || pinch || !Number.isFinite(e.scale)) return;
    e.preventDefault();
    scale(gestureZoom * e.scale, e.clientY ? e.clientY - scroll.getBoundingClientRect().top : undefined);
  });
  scroll.addEventListener("gestureend", () => {
    if (gestureZoom) remember("scale", zoom);
    gestureZoom = 0;
  });
  // Reserve the screen edges for system navigation and event cards for dragging.
  let swipe;
  const reducedMotion = matchMedia("(prefers-reduced-motion: reduce)");
  function cancelSwipe() {
    swipe = null;
    grid.style.removeProperty("translate");
  }
  scroll.addEventListener("touchstart", e => {
    cancelSwipe();
    if (busy || e.touches.length !== 1 || e.target.closest(".pl-event")) return;
    const finger = e.touches[0];
    if (finger.clientX < 24 || finger.clientX > innerWidth - 24) return;
    swipe = {x:finger.clientX, y:finger.clientY, horizontal:false};
  }, {passive:true});
  scroll.addEventListener("touchmove", e => {
    if (!swipe || e.touches.length !== 1) return;
    const dx = e.touches[0].clientX - swipe.x;
    const dy = e.touches[0].clientY - swipe.y;
    if (!swipe.horizontal) {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < 9) return;
      if (Math.abs(dx) < 1.5 * Math.abs(dy)) return cancelSwipe();
      swipe.horizontal = true;
    }
    if (e.cancelable) e.preventDefault();
    if (!reducedMotion.matches) grid.style.translate = Math.max(-28, Math.min(28, dx / 5)) + "px";
  }, {passive:false});
  scroll.addEventListener("touchend", e => {
    if (!swipe) return;
    const dx = e.changedTouches[0].clientX - swipe.x;
    const dy = e.changedTouches[0].clientY - swipe.y;
    const horizontal = swipe.horizontal;
    cancelSwipe();
    if (!horizontal) return;
    if (e.cancelable) e.preventDefault();
    if (Math.abs(dx) >= 48 && Math.abs(dx) > 1.5 * Math.abs(dy)) step(dx < 0 ? 1 : -1);
  }, {passive:false});
  scroll.addEventListener("touchcancel", cancelSwipe);

  function gap([a,b]) { return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY); }
  scroll.addEventListener("touchstart", e => {
    if (!days || e.touches.length !== 2) return;
    e.preventDefault();
    pinch = {start: Math.max(1, gap(e.touches)), zoom,
      y: (e.touches[0].clientY + e.touches[1].clientY) / 2 - scroll.getBoundingClientRect().top};
  }, {passive:false});
  scroll.addEventListener("touchmove", e => {
    if (!pinch || e.touches.length !== 2) return;
    e.preventDefault();
    scale(pinch.zoom * gap(e.touches) / pinch.start, pinch.y);
  }, {passive:false});
  function endPinch() {
    if (pinch) remember("scale", zoom);
    pinch = null;
  }
  scroll.addEventListener("touchend", endPinch);
  scroll.addEventListener("touchcancel", endPinch);

  function updateFilters() {
    const n = [showEvents(),showAlarms(),showDone()].filter(Boolean).length;
    $("filters").classList.toggle("filtered", n < 3);
  }
  for (const key of ["events-on", "alarms-on", "done-on"]) {
    $(key).checked = preference(key) !== "false";
    $(key).onchange = () => {
      remember(key, $(key).checked);
      updateFilters();
      if (selected) render();
    };
  }
  updateFilters();
  document.addEventListener("click", e => {
    if (!$("filters").contains(e.target)) $("filters").open = false;
  });

  async function api(path, body) {
    const response = await fetch("/automations/planner/" + path, body ? {
      method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)
    } : {cache: "no-store"});
    if (response.status === 401 || response.redirected) throw Error("Сеанс завершён. Открой расписание заново.");
    const result = await response.json();
    if (!response.ok) throw Error(result.error || "Не удалось сохранить изменения.");
    return result;
  }

  let pendingDate = "", preferredDay = 0;
  async function load(value, focus, paging = false) {
    const id = ++requestID;
    if (value && !/^\d{4}-\d{2}-\d{2}$/.test(value)) value = "";
    if (!paging) preferredDay = 0;
    pendingDate = value && Number.isFinite(midnight(value)) ? value : "";
    scroll.setAttribute("aria-busy", "true");
    $("status").textContent = "";
    $("add").disabled = true;
    if (journal && days === 0) {
      if (!value || !Number.isFinite(midnight(value)) || date(midnight(value)) !== value) value = journalLink.dataset.today;
      selected = value;
      $("date").value = selected;
      events = []; alarms = []; tasks = []; completed = [];
      noteDays.clear();
      scroll.hidden = false;
      render();
    }
    try {
      const view = days === 0 ? "month" : days === 7 ? "week" : "day";
      const data = await api("data?view=" + view + (value ? "&date=" + encodeURIComponent(value) : ""));
      if (id !== requestID) return;
      selected = value || data.today;
      shift = data.offset * 3600;
      noteDays = new Set(data.note_days || []);
      events = data.events || [];
      tasks = data.tasks || [];
      alarms = data.alarms || [];
      completed = data.completed || [];
      historyUnavailable = !!data.history_unavailable;
      $("zone").textContent = "UTC" + (data.offset >= 0 ? "+" : "") + data.offset;
      $("date").value = selected;
      $("add").disabled = false;
      const initial = scroll.hidden || grid.classList.contains("pl-month");
      scroll.hidden = false;
      render();
      if (days === 0) return;
      const hour = grid.lastChild.offsetHeight / 24;
      if (initial || focus != null) {
        const first = [...(showEvents() ? events.map(e => e.start_unix + shift) : []),
          ...(showAlarms() ? alarms.map(a => a.fire_unix + shift) : [])].filter(t => date(t) === selected).sort((a,b) => a-b)[0];
        const target = focus ?? first ?? (selected === date(now()) ? now() : midnight(selected) + 9 * 3600);
        scroll.scrollTop = Math.max(0, target % day / 3600 - 1) * hour;
      }
    } catch (error) {
      if (id !== requestID) return;
      $("status").textContent = "Не удалось обновить расписание. " + error.message;
      $("date").value = selected;
    } finally {
      if (id === requestID) {
        pendingDate = "";
        scroll.removeAttribute("aria-busy");
      }
    }
  }

  function monthRows(t, key) {
    const rows = [];
    if (showEvents()) for (const event of events) {
      const start = event.start_unix + shift, end = event.end_unix + shift;
      if (start >= t + day || end <= t) continue;
      const label = (start < t ? stamp(start) : clock(start)) + "–" +
        (end >= t + day ? stamp(end) : clock(end)) + " · " + event.title;
      rows.push({start, label, title:event.title, tone:color(event.category), open:() => edit(event)});
    }
    for (const alarm of daySignals(t)) {
      const start = alarm.fire_unix + shift;
      rows.push({start, label:clock(start) + " · " + alarm.title, title:alarm.title,
        tone:colors[0], open:() => showSignals([alarm])});
    }
    rows.sort((a,b) => a.start - b.start);
    if (showDone()) for (const item of completed) {
      if (item.date === key) rows.push({label:"✓ " + item.title, title:item.title, tone:colors[1], done:true});
    }
    return rows;
  }

  function showDay(t, rows) {
    const panel = $("signals");
    panel.replaceChildren();
    $("details-heading").textContent = dayLabel(t);
    for (const row of rows) {
      const item = append(panel, row.open ? "button" : "p", "pl-agenda", row.label);
      item.style.setProperty("--tone", row.tone);
      if (row.open) item.onclick = () => { $("details").close(); row.open(); };
    }
    const timeline = append(panel, "button", "pl-timeline", "Показать день");
    timeline.onclick = () => { $("details").close(); days = 1; load(date(t)); };
    $("details").showModal();
  }

  function renderMonth() {
    const first = midnight(selected.slice(0, 7) + "-01");
    const start = first - (new Date(first * 1000).getUTCDay() + 6) % 7 * day;
    for (const label of ["Пн","Вт","Ср","Чт","Пт","Сб","Вс"]) append(grid, "div", "pl-head", label);
    for (let i = 0; i < 42; i++) {
      const t = start + i * day;
      const key = date(t);
      const outside = key.slice(0, 7) !== selected.slice(0, 7);
      if (i >= 28 && i % 7 === 0 && outside) break;
      const cell = append(grid, "div", "pl-cell");
      cell.classList.toggle("outside", outside);
      cell.classList.toggle("current", key === selected);
      cell.classList.toggle("has-note", noteDays.has(key));
      const number = append(cell, "button", "pl-number");
      number.dataset.day = String(Number(key.slice(-2)));
      if (key === date(now())) number.setAttribute("aria-current", "date");
      number.title = (journal ? "Открыть дневник за " : "Расписание на ") + dayLabel(t) + (noteDays.has(key) ? " · Есть заметка" : "");
      number.setAttribute("aria-label", number.title);
      cell.onclick = () => {
        if (journal) location.assign(journalURL(key));
        else { days = 1; load(key); }
      };
      const rows = monthRows(t, key);
      cell.setAttribute("aria-label", key + ", записей: " + rows.length);
      const visible = rows.length > 5 ? 4 : 5;
      for (const row of rows.slice(0, visible)) {
        const chip = append(cell, "button", "pl-chip", row.title);
        chip.style.setProperty("--tone", row.tone);
        chip.classList.toggle("finished", row.done === true);
        chip.title = row.label;
        chip.setAttribute("aria-label", row.label);
        chip.onclick = e => { e.stopPropagation(); showDay(t, rows); };
      }
      if (rows.length > visible) {
        const more = append(cell, "button", "pl-more", "+" + (rows.length - visible));
        more.setAttribute("aria-label", "Все записи за " + dayLabel(t));
        more.onclick = e => { e.stopPropagation(); showDay(t, rows); };
      }
    }
    scroll.scrollTop = scroll.scrollLeft = 0;
  }

  function render() {
    journalLink.href = journalURL(selected);
    journalLink.textContent = "Дневник · " + dayLabel(midnight(selected));
    const dateValue = new Date(midnight(selected) * 1000);
    const period = days === 0 ? ["Предыдущий месяц","Следующий месяц"] :
      days === 7 ? ["Предыдущая неделя","Следующая неделя"] : ["Предыдущий день","Следующий день"];
    $("prev").setAttribute("aria-label", period[0]);
    $("next").setAttribute("aria-label", period[1]);
    if (days === 7) {
      const first = weekStart(midnight(selected));
      const last = first + 6 * day;
      const left = date(first).slice(0,7) === date(last).slice(0,7) ?
        Number(date(first).slice(-2)) : dayLabel(first);
      $("period").textContent = left + "–" + dayLabel(last) + " " + date(last).slice(0,4);
    } else {
      $("period").textContent = dateValue.toLocaleDateString("ru", {
        month:"long", timeZone:"UTC"
      }) + " " + selected.slice(0,4);
    }
    grid.replaceChildren();
    grid.classList.toggle("pl-week", days === 7);
    grid.classList.toggle("pl-month", days === 0);
    $("month").setAttribute("aria-pressed", days === 0);
    $("day").setAttribute("aria-pressed", days === 1);
    $("week").setAttribute("aria-pressed", days === 7);
    if (days === 0) renderMonth();
    else renderHours();
    renderTasks();
  }

  function weekStart(t) {
    return t - (new Date(t * 1000).getUTCDay() + 6) % 7 * day;
  }

  function renderHours() {
    const start = midnight(selected);
    const monday = days === 1 ? start : weekStart(start);
    const dates = Array.from({length: days}, (_, i) => monday + i * day);
    grid.style.setProperty("--days", days);
    append(grid, "div", "pl-head");
    for (const t of dates) {
      const caption = new Date(t * 1000).toLocaleDateString("ru", {
        weekday: days === 1 ? "long" : "short", day: "numeric", month: "short", timeZone: "UTC"
      });
      const head = append(grid, "button", "pl-head", days === 1 ? caption : ["Пн","Вт","Ср","Чт","Пт","Сб","Вс"][(t-monday)/day]);
      head.setAttribute("aria-label", caption);
      if (days === 7) append(head, "strong", "", String(new Date(t * 1000).getUTCDate()));
      head.classList.toggle("current", t === start);
      if (date(t) === date(now())) head.setAttribute("aria-current", "date");
      head.onclick = () => { days = 1; load(date(t)); };
    }
    const rail = append(grid, "div", "pl-rail");
    for (let h = 0; h < 24; h++) append(rail, "div", "", clock(h * 3600));
    for (const t of dates) {
      const col = append(grid, "div", "pl-column");
      col.dataset.start = t;
      col.ondragover = ev => {
        if (ev.dataTransfer.types.includes("application/x-notes-task")) ev.preventDefault();
      };
      col.ondrop = ev => {
        const task = tasks[ev.dataTransfer.getData("application/x-notes-task")];
        if (!task) return;
        ev.preventDefault();
        const pos = ev.clientY - col.getBoundingClientRect().top;
        edit(null, t + Math.floor(pos / col.offsetHeight * 96) * quarter, task);
      };
      col.onclick = ev => {
        if (ev.target !== col) return;
        const pos = ev.clientY - col.getBoundingClientRect().top;
        edit(null, t + Math.floor(pos / col.offsetHeight * 96) * quarter);
      };
      if (date(t) === date(now())) append(col, "div", "pl-now").style.top = percent(now() - t);
      if (showEvents()) layout(col, t);
      renderSignals(col, t);
    }
  }

  function daySignals(t) {
    if (!showAlarms()) return [];
    return alarms.filter(a => a.fire_unix + shift >= t && a.fire_unix + shift < t + day &&
      !(a.event_id && showEvents() && events.some(e => e.id === a.event_id &&
        Math.floor(e.start_unix / 60) === Math.floor(a.fire_unix / 60))))
      .sort((a,b) => a.fire_unix - b.fire_unix);
  }

  function showSignals(group) {
    $("signals").replaceChildren();
    $("details-heading").textContent = group.length === 1 ? "Напоминание" : "Напоминания";
    for (const alarm of group) {
      const t = alarm.fire_unix + shift;
      const item = append($("signals"), "div", "pl-signal");
      const linked = alarm.event_id && events.find(e => e.id === alarm.event_id);
      append(item, "strong", "", alarm.title);
      if (linked) {
        const start = linked.start_unix + shift;
        const when = date(t) === date(start) ? clock(start) : stamp(start);
        append(item, "p", "", "Событие · " + (linked.title === alarm.title ? "" : linked.title + " · ") + when);
      }
      const state = alarm.fired ? "Сработало" : t < now() ? "Время прошло" : "Запланировано";
      append(item, "p", "", stamp(t) + " · " + state);
      if (alarm.create_task) append(item, "small", "", "При срабатывании создаётся задача");
    }
    if (group.some(a => a.fired)) append($("signals"), "small", "", "Время указано по расписанию, для старых записей возможно время обработки. Точное время доставки на устройство неизвестно.");
    $("details").showModal();
  }
  $("dismiss").onclick = () => $("details").close();

  function renderSignals(column, t) {
    const groups = [];
    for (const alarm of daySignals(t)) {
      const last = groups.at(-1);
      const pixelsPerSecond = baseHeight * zoom / 100 / 3600;
      if (last && (alarm.fire_unix - last[0].fire_unix) * pixelsPerSecond < 28) last.push(alarm);
      else groups.push([alarm]);
    }
    const cards = [...column.querySelectorAll(".pl-event")];
    cards.forEach(card => card.classList.remove("with-alarm"));
    for (const group of groups) {
      const first = group[0], fire = first.fire_unix + shift;
      const marker = append(column, "button", "pl-alarm");
      marker.style.setProperty("--tone", colors[0]);
      marker.classList.toggle("past", group.every(a => a.fired || a.fire_unix + shift < now()));
      const y = (fire - t) * baseHeight * zoom / 100 / 3600;
      marker.style.top = "clamp(11px, " + percent(fire - t) + ", 100% - 11px)";
      // Leave room for a tappable dot beside short or overlapping cards.
      const center = Math.min(Math.max(11, y), column.offsetHeight - 11);
      for (const card of cards) {
        if (card.offsetTop < center + 13 && card.offsetTop + card.offsetHeight > center - 13) {
          marker.classList.add("dot");
          card.classList.add("with-alarm");
        }
      }
      marker.title = group.map(a => clock(a.fire_unix + shift) + " " + a.title).join(" · ");
      marker.setAttribute("aria-label", "Напоминание · " + marker.title);
      append(marker, "b", "pl-clock", clock(fire));
      append(marker, "span", "", first.title);
      if (group.length > 1) append(marker, "b", "pl-extra", "+" + (group.length - 1));
      marker.onclick = () => showSignals(group);
    }
  }

  function renderTasks() {
    const done = $("completed");
    done.replaceChildren();
    if (showDone() && historyUnavailable) append(done, "small", "", "История выполненных задач временно недоступна.");
    if (showDone() && completed.length) {
      append(done,"h2","","Выполнено · " + completed.length);
      const dates = [...new Set(completed.map(item => item.date))].sort();
      for (const key of dates) {
        const items = completed.filter(item => item.date === key);
        const block = append(done, "details", "pl-done");
        block.open = days === 1;
        append(block, "summary", "", dayLabel(midnight(key)) + " · " + items.length);
        for (const item of items) append(block, "p", "", "✓ " + item.title);
      }
    }
    $("tasks").replaceChildren();
    if (tasks.length) {
      append($("tasks"), "h2", "", "Задачи на " + selected.split("-").reverse().join("."));
      for (const task of tasks) {
        const button = append($("tasks"), "button", "", "＋ " + task.title);
        button.draggable = days !== 0;
        button.ondragstart = ev => ev.dataTransfer.setData("application/x-notes-task", String(tasks.indexOf(task)));
        button.onclick = () => edit(null, defaultStart(), task);
      }
    }
  }

  const percent = seconds => (100 * seconds / day) + "%";
  // Give intersecting events separate lanes, reclaim all lanes after a gap.
  function layout(column, t) {
    const list = events.filter(e => e.start_unix + shift < t + day && e.end_unix + shift > t)
      .sort((a, b) => a.start_unix - b.start_unix);
    let group = [], ends = [];
    function flush() {
      for (const {event, lane} of group) card(column, t, event, lane, ends.length);
      group = []; ends = [];
    }
    for (const event of list) {
      if (ends.every(end => end <= event.start_unix)) flush();
      let lane = ends.findIndex(end => end <= event.start_unix);
      if (lane < 0) lane = ends.length;
      ends[lane] = event.end_unix;
      group.push({event, lane});
    }
    flush();
  }

  function card(column, t, event, lane, count) {
    const start = event.start_unix + shift, end = event.end_unix + shift;
    const from = Math.max(start, t), to = Math.min(end, t + day);
    const time = (start < t ? "← " : "") + clock(start) + "–" + clock(end) + (end > t + day ? " →" : "");
    const button = append(column, "button", "pl-event");
    append(button, "strong", "", event.title);
    const fire = start - event.reminder_minutes * 60;
    const bell = showAlarms() && event.reminder_minutes >= 0 ?
      "🔔 " + (date(fire) === date(start) ? clock(fire) : stamp(fire)) : "";
    const details = [time, bell, event.category].filter(Boolean).join(" · ");
    append(button, "span", "", details);
    button.title = event.title + " · " + details;
    button.setAttribute("aria-label", button.title);
    button.classList.toggle("compact", to - from < 1800);
    button.style.setProperty("--tone", color(event.category));
    Object.assign(button.style, {
      top: percent(from - t), height: percent(to - from),
      left: lane * 100 / count + "%", width: "calc(" + 100 / count + "% - 2px - var(--alarm-gap, 0px))"
    });
    if (lane === count - 1) button.classList.add("last-lane");
    if (to === end && to - from >= 1800) append(button, "i", "");
    button.onclick = ev => { ev.stopPropagation(); edit(event); };
    button.onpointerdown = down => {
      if (busy || !down.isPrimary || down.button !== 0) return;
      const resize = down.target.tagName === "I";
      const rect = column.getBoundingClientRect();
      let moved = false, change = null, canceled = false;
      button.setPointerCapture(down.pointerId);
      button.onpointermove = move => {
        if (pinch) canceled = true;
        if (canceled) return;
        const dx = move.clientX - down.clientX, dy = move.clientY - down.clientY;
        if (!moved && Math.hypot(dx, dy) < 6) return;
        moved = true;
        const x = Math.max(0, Math.min(days-1, Math.floor((move.clientX - grid.getBoundingClientRect().left - $("grid").querySelector(".pl-rail").offsetWidth) / rect.width)));
        const shiftDays = Number(grid.querySelectorAll(".pl-column")[x].dataset.start) - t;
        const delta = Math.round(dy / rect.height * 96) * quarter + shiftDays;
        const a = resize ? start : start + delta;
        const b = resize ? Math.max(start + quarter, end + delta) : end + delta;
        change = {...event, start_unix:a-shift, end_unix:b-shift};
        button.classList.add("moving");
        button.textContent = clock(a) + "–" + clock(b) + " " + event.title;
        button.style.transform = "translate(" + (shiftDays / day * rect.width) + "px," + (resize ? 0 : (delta-shiftDays)*rect.height/day) + "px)";
        if (resize) button.style.height = percent(b-from);
      };
      button.onlostpointercapture = () => {
        button.onpointermove = null;
        if (!moved) return;
        button.onclick = null;
        render();
        if (!pinch && !canceled && change && (change.start_unix !== event.start_unix || change.end_unix !== event.end_unix)) {
          mutate("save", change);
        }
      };
      button.onpointercancel = () => { change = null; };
    };
  }

  function defaultStart() {
    return selected === date(now()) ? (Math.floor(now() / quarter) + 1) * quarter : midnight(selected) + 9 * 3600;
  }
  function describe() {
    const start = seconds($("start").value), end = seconds($("end").value);
    const reminder = Number($("reminder").value);
    const choice = $("task").value;
    $("duration").textContent = end > start ? "Длительность · " + durationLabel(end - start) : "";
    $("fire").textContent = reminder >= 0 && Number.isFinite(start) ?
      "Уведомление · " + stamp(start - reminder * 60) + " (" + $("zone").textContent + ")" : "";
    $("task-info").textContent = choice === "create" ?
      "Задача с названием события появится в дневнике через несколько секунд после сохранения. Её дата не изменится при переносе события." :
      choice ? "При переносе события дата задачи в дневнике останется прежней." : "";
  }
  $("end").oninput = $("reminder").onchange = describe;

  function edit(event, start, task) {
    if (busy) return;
    current = event;
    draftID = event?.id || crypto.randomUUID();
    $("error").textContent = "";
    $("heading").textContent = event ? "Событие" : "Новое событие";
    $("delete").hidden = !event;
    $("delete").textContent = "Удалить";
    $("title").value = event?.title || task?.title || "";
    let previous = event ? event.start_unix + shift : start;
    $("start").value = local(previous);
    $("end").value = local(event ? event.end_unix + shift : start + 3600);
    $("start").onchange = () => {
      const next = seconds($("start").value);
      const duration = seconds($("end").value) - previous;
      if (!Number.isFinite(next)) return;
      $("end").value = local(next + (duration > 0 ? duration : 3600));
      previous = next;
      describe();
    };
    $("category").value = event?.category || "";
    $("options").replaceChildren();
    for (const name of new Set([...categories, ...events.map(e => e.category).filter(Boolean)])) {
      $("options").append(new Option(name, name));
    }
    $("reminder").value = String(event?.reminder_minutes ?? -1);
    $("task").replaceChildren(new Option("Без задачи", ""));
    if (!event?.task_id) $("task").append(new Option("Создать задачу в день начала", "create"));
    if (event?.task_id) {
      const linked = tasks.find(t => t.id === event.task_id);
      $("task").append(new Option(linked?.title || "Связанная задача · " + event.task_date, "keep"));
      $("task").value = "keep";
    }
    tasks.forEach((item, index) => {
      if (event?.task_id && event.task_id === item.id) return;
      $("task").append(new Option(item.title, String(index)));
      if (item === task) $("task").value = String(index);
    });
    $("task").onchange = () => {
      describe();
      const chosen = tasks[$("task").value];
      if (chosen && !$("title").value.trim()) $("title").value = chosen.title;
    };
    describe();
    dialog.showModal();
  }

  async function mutate(action, payload) {
    if (busy) return;
    busy = true;
    const modal = dialog.open;
    $("save").disabled = $("delete").disabled = $("close").disabled = true;
    const output = modal ? $("error") : $("status");
    output.textContent = "";
    try {
      await api(action, payload);
      if (modal) dialog.close();
      const focus = action === "save" && modal ? payload.start_unix + shift : null;
      await load(focus == null ? selected : date(focus), focus);
    } catch (error) {
      output.textContent = error.message || "Не удалось сохранить. Обнови расписание.";
      if (!modal) render();
    } finally {
      busy = false;
      $("save").disabled = $("delete").disabled = $("close").disabled = false;
    }
  }

  $("form").onsubmit = ev => {
    ev.preventDefault();
    const choice = $("task").value;
    const task = tasks[choice];
    const payload = {
      id: draftID, version: current?.version || 0, create_task: choice === "create",
      title: $("title").value.trim(), category: $("category").value.trim(),
      start_unix: seconds($("start").value) - shift, end_unix: seconds($("end").value) - shift,
      reminder_minutes: Number($("reminder").value),
      task_id: choice === "keep" ? current.task_id : task?.id || "",
      task_date: choice === "keep" ? current.task_date : task?.date || "",
      task_title: task?.title, task_index: task?.index
    };
    if (!payload.title) { $("error").textContent = "Укажи название события."; return; }
    if (payload.end_unix <= payload.start_unix) {
      $("error").textContent = "Окончание должно быть позже начала."; return;
    }
    mutate("save", payload);
  };
  $("delete").onclick = () => {
    if ($("delete").textContent === "Удалить") {
      $("delete").textContent = "Да, удалить";
      $("error").textContent = "Удалить событие и его напоминание? Задача останется.";
      return;
    }
    mutate("delete", {id:current.id, version:current.version});
  };
  dialog.oncancel = ev => { if (busy) ev.preventDefault(); };
  $("close").onclick = () => dialog.close();
  $("add").onclick = () => edit(null, defaultStart());
  $("date").onchange = () => { if ($("date").value) load($("date").value); };
  function step(direction) {
    const key = pendingDate || selected;
    if (!key || busy) return;
    if (days) return load(date(midnight(key) + direction * days * day), undefined, true);
    // Keep the intended day when paging through a shorter month, e.g. Jan 31 → Feb 28 → Mar 31.
    preferredDay ||= Number(key.slice(-2));
    const target = new Date(midnight(key) * 1000);
    target.setUTCMonth(target.getUTCMonth() + direction + 1, 0);
    target.setUTCDate(Math.min(preferredDay, target.getUTCDate()));
    load(target.toISOString().slice(0,10), undefined, true);
  }
  $("prev").onclick = () => step(-1);
  $("next").onclick = () => step(1);
  $("month").onclick = () => { days = 0; load(selected); };
  $("today").onclick = () => load("", now());
  $("day").onclick = () => { days = 1; load(selected); };
  $("week").onclick = () => { days = 7; load(selected); };
  load(params.get("date") || "");
})();
