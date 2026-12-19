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
  const categories = ["Личное", "Работа", "Спорт", "Учёба", "Здоровье", "Отдых"];
  const colors = ["#9261dc", "#4386dc", "#1aaf92", "#ca8b21", "#df5f75", "#3da8c7"];
  function color(name) {
    if (!name) return colors[0];
    const index = categories.indexOf(name);
    if (index >= 0) return colors[index];
    let hash = 0;
    for (const c of name) hash = (hash * 31 + c.codePointAt(0)) % 360;
    return "hsl(" + hash + " 60% 50%)";
  }
  function append(parent, tag, className, text = "") {
    const node = document.createElement(tag);
    node.className = className;
    node.textContent = text;
    parent.append(node);
    return node;
  }
  let selected = "";
  let shift = 0, events = [], tasks = [], current, busy = false;
  let days = matchMedia("(min-width: 830px)").matches ? 7 : 1;
  let requestID = 0;
  const grid = $("grid"), scroll = $("scroll"), dialog = $("dialog");

  async function api(path, body) {
    const response = await fetch("/automations/planner/" + path, body ? {
      method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body)
    } : {cache: "no-store"});
    if (response.status === 401 || response.redirected) throw Error("Сеанс завершён. Открой расписание заново.");
    const result = await response.json();
    if (!response.ok) throw Error(result.error || "Не удалось сохранить изменения.");
    return result;
  }

  async function load(value, focus) {
    const id = ++requestID;
    if (value && !/^\d{4}-\d{2}-\d{2}$/.test(value)) value = "";
    $("status").textContent = "";
    $("add").disabled = true;
    try {
      const data = await api("data" + (value ? "?date=" + encodeURIComponent(value) : ""));
      if (id !== requestID) return;
      selected = value || data.today;
      shift = data.offset * 3600;
      events = data.events || [];
      tasks = data.tasks || [];
      $("zone").textContent = "UTC" + (data.offset >= 0 ? "+" : "") + data.offset;
      $("date").value = selected;
      $("add").disabled = false;
      const initial = scroll.hidden || grid.classList.contains("pl-month");
      scroll.hidden = false;
      render();
      if (days === 0) return;
      const hour = grid.lastChild.offsetHeight / 24;
      if (initial || focus != null) {
        const first = events.map(e => e.start_unix + shift).filter(t => date(t) === selected).sort((a,b) => a-b)[0];
        const target = focus ?? first ?? (selected === date(now()) ? now() : midnight(selected) + 9 * 3600);
        scroll.scrollTop = Math.max(0, target % day / 3600 - 1) * hour;
      }
    } catch (error) {
      if (id !== requestID) return;
      $("status").textContent = "Не удалось обновить расписание. " + error.message;
      $("date").value = selected;
    }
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
      const cell = append(grid, "button", "pl-cell", String(Number(key.slice(-2))));
      cell.classList.toggle("outside", outside);
      cell.classList.toggle("current", key === selected);
      const items = events.filter(e => e.start_unix + shift < t + day && e.end_unix + shift > t)
        .sort((a,b) => a.start_unix - b.start_unix);
      for (const item of items.slice(0, 3)) {
        const label = append(cell, "span", "", item.title);
        label.style.setProperty("--tone", color(item.category));
      }
      if (items.length > 3) append(cell,"small","","+" + (items.length-3));
      cell.setAttribute("aria-label", key + ", событий: " + items.length);
      cell.onclick = () => { days = 1; load(key); };
    }
    scroll.scrollTop = scroll.scrollLeft = 0;
  }

  function render() {
    grid.replaceChildren();
    grid.classList.toggle("pl-month", days === 0);
    $("hint").hidden = days === 0;
    $("month").setAttribute("aria-pressed", days === 0);
    $("day").setAttribute("aria-pressed", days === 1);
    $("week").setAttribute("aria-pressed", days === 7);
    if (days === 0) renderMonth();
    else renderHours();
    renderTasks();
  }

  function renderHours() {
    const start = midnight(selected);
    const weekday = (new Date(start * 1000).getUTCDay() + 6) % 7;
    const monday = days === 1 ? start : start - weekday * day;
    const dates = Array.from({length: days}, (_, i) => monday + i * day);
    grid.style.setProperty("--days", days);
    append(grid, "div", "pl-head");
    for (const t of dates) {
      const caption = new Date(t * 1000).toLocaleDateString("ru", {
        weekday: days === 1 ? "long" : "short", day: "numeric", month: "short", timeZone: "UTC"
      });
      const head = append(grid, "button", "pl-head", caption);
      head.classList.toggle("current", t === start);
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
      layout(col, t);
    }
    if (days === 7) scroll.scrollLeft = Math.max(0, (weekday + .5) * grid.lastChild.offsetWidth - scroll.clientWidth / 2 + rail.offsetWidth);
  }

  function renderTasks() {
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
    const button = append(column, "button", "pl-event", event.title);
    const details = [time, event.category, event.reminder_minutes >= 0 ? "🔔" : ""].filter(Boolean).join(" · ");
    append(button, "span", "", details);
    button.title = event.title + " · " + details;
    button.setAttribute("aria-label", button.title);
    button.classList.toggle("compact", to - from < 1800);
    button.style.setProperty("--tone", color(event.category));
    Object.assign(button.style, {
      top: percent(from - t), height: percent(to - from),
      left: lane * 100 / count + "%", width: "calc(" + 100 / count + "% - 2px)"
    });
    if (to === end && to - from >= 1800) append(button, "i", "");
    button.onclick = ev => { ev.stopPropagation(); edit(event); };
    button.onpointerdown = down => {
      if (busy || !down.isPrimary || down.button !== 0) return;
      const resize = down.target.tagName === "I";
      const rect = column.getBoundingClientRect();
      let moved = false, change = null;
      button.setPointerCapture(down.pointerId);
      button.onpointermove = move => {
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
        if (change && (change.start_unix !== event.start_unix || change.end_unix !== event.end_unix)) {
          mutate("save", change);
        }
      };
      button.onpointercancel = () => { change = null; };
    };
  }

  function defaultStart() {
    return selected === date(now()) ? (Math.floor(now() / quarter) + 1) * quarter : midnight(selected) + 9 * 3600;
  }
  function edit(event, start, task) {
    if (busy) return;
    current = event;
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
    };
    $("category").value = event?.category || "";
    $("options").replaceChildren();
    for (const name of new Set([...categories, ...events.map(e => e.category).filter(Boolean)])) {
      $("options").append(new Option(name, name));
    }
    $("reminder").value = String(event?.reminder_minutes ?? -1);
    $("task").replaceChildren(new Option("Без задачи", ""));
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
      const chosen = tasks[$("task").value];
      if (chosen && !$("title").value.trim()) $("title").value = chosen.title;
    };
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
      id: current?.id || "", version: current?.version || 0,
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
    if (!selected) return;
    if (days) return load(date(midnight(selected) + direction * days * day));
    const first = new Date(selected.slice(0, 7) + "-01T00:00:00Z");
    first.setUTCMonth(first.getUTCMonth() + direction);
    load(first.toISOString().slice(0,10));
  }
  $("prev").onclick = () => step(-1);
  $("next").onclick = () => step(1);
  $("month").onclick = () => { days = 0; load(selected); };
  $("today").onclick = () => load("", now());
  $("day").onclick = () => { days = 1; load(selected); };
  $("week").onclick = () => { days = 7; load(selected); };
  load(new URLSearchParams(location.search).get("date") || "");
})();
