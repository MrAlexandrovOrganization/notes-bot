"use strict";

// Keep the real Notes navigation visible without enabling unrelated demo actions.
for (const node of document.querySelectorAll("a, .notes-group button, .notes-group summary, .notes-date summary")) {
  if (node.pathname === "/day" || node.pathname === "/review") continue;
  node.setAttribute("aria-disabled", "true");
  node.tabIndex = -1;
  node.removeAttribute("href");
  if (node.tagName === "BUTTON") node.disabled = true;
}

if (document.querySelector(".review")) startReview();

function startReview() {
  const byID = id => document.getElementById(id);
  const login = byID("unlock");
  let key = "";
  const headers = () => key ? {Authorization:"Bearer " + key} : {};
  const timeout = login ? 20000 : 8000;
  const input = byID("custom").querySelector("input");
  let session, retry, busy = false, epoch = 0;
  const labels = new Map([["diary","Дневник"], ["location","Локации"], ["gallery","Галерея"], ["pilot","Пилот"]]);

  const dialog = byID("material");
  const content = byID("material-body");
  let restorePhoto, reading, prefetch;
  function closeMaterial() {
    reading?.abort();
    restorePhoto?.();
    restorePhoto = null;
    content.replaceChildren();
    dialog.close();
  }
  dialog.oncancel = event => { event.preventDefault(); closeMaterial(); };
  byID("close-material").onclick = closeMaterial;

  function openMaterial(title, kind) {
    dialog.className = kind;
    byID("material-title").textContent = title;
    dialog.showModal();
    content.scrollTop = content.scrollLeft = 0;
  }

  async function readNote(note) {
    reading?.abort();
    reading = new AbortController();
    const signal = reading.signal;
    content.textContent = "Загружаем заметку…";
    try {
      const response = await fetch("/api/evidence/note/" + note.ref, {
        headers:headers(), signal: AbortSignal.any([signal, AbortSignal.timeout(timeout)]), redirect:"error"
      });
      if (!response.ok) throw response.status;
      const {text} = await response.json();
      if (!text?.trim()) throw new Error();
      if (signal.aborted) return;
      const start = note.caption ? text.indexOf(note.caption) : -1;
      if (start < 0) {
        content.textContent = text;
        return;
      }
      const mark = document.createElement("mark");
      mark.textContent = note.caption;
      content.replaceChildren(text.slice(0, start), mark, text.slice(start + note.caption.length));
      mark.scrollIntoView({block:"center"});
    } catch {
      if (signal.aborted) return;
      content.textContent = "Не удалось открыть заметку. ";
      const retryNote = document.createElement("button");
      retryNote.textContent = "Повторить";
      retryNote.onclick = () => readNote(note);
      content.append(retryNote);
    }
  }

  function showPhoto(photo, alt) {
    const preview = document.createElement("button");
    preview.className = "preview";
    const image = new Image();
    image.alt = alt || photo.caption;
    const label = document.createElement("span");
    function load() {
      preview.disabled = true;
      preview.textContent = "Загружаем изображение…";
      image.src = "/api/evidence/image/" + photo.ref;
    }
    image.onerror = () => {
      preview.disabled = false;
      preview.textContent = "Изображение недоступно · Повторить";
      preview.onclick = load;
    };
    image.onload = () => {
      preview.disabled = false;
      label.textContent = "Увеличить";
      preview.replaceChildren(image, label);
      preview.onclick = () => {
        // Reuse the decoded image. Opening it does not fetch another copy.
        const zoom = document.createElement("button");
        zoom.className = "zoom";
        zoom.setAttribute("aria-label","Изменить масштаб");
        zoom.onclick = () => zoom.classList.toggle("enlarged");
        zoom.append(image);
        content.replaceChildren(zoom);
        restorePhoto = () => preview.prepend(image);
        openMaterial(photo.title, "image");
      };
    };
    byID("photos").append(preview);
    load();
  }

  function materials(card) {
    closeMaterial();
    byID("photos").replaceChildren();
    byID("notes").replaceChildren();
    if (!card) return;
    const items = (card.materials || []).filter(m => /^[a-z0-9-]+$/.test(m.ref));
    const [date, ...description] = card.context.split("\n");
    byID("context").textContent = items.some(m => m.kind === "image") ? date : card.context;
    for (const item of items) {
      if (item.kind === "image") showPhoto(item, description.join(" "));
      if (item.kind !== "note") continue;
      const quote = document.createElement("blockquote");
      const link = document.createElement("button");
      quote.textContent = item.caption;
      link.textContent = "Открыть заметку · " + item.title;
      link.onclick = () => {
        if (login && (busy || retry)) return;
        openMaterial("Дневник · " + item.title, "note");
        readNote(item);
      };
      byID("notes").append(quote, link);
    }
  }

  function draw(s) {
    const card = s.card;
    const changed = !session || session.card?.id !== card?.id ||
      session.card?.revision !== card?.revision || session.card?.turn !== card?.turn;
    session = s;
    byID("count").textContent = "Ответов сегодня · " + s.done;
    byID("undo").hidden = !s.undo;
    byID("offline").checked = s.offline;
    byID("pending").textContent = s.pending ? "Ожидают подтверждения источника · " + s.pending :
      s.offline ? "Ответы будут отправлены при подключении" : "";
    byID("card").hidden = byID("defer").hidden = !card;
    byID("pause").hidden = Boolean(card);
    if (changed) {
      materials(card);
      input.value = "";
      window.scrollTo(0,0);
    }
    if (!card) {
      const title = byID("pause").querySelector("h2");
      title.textContent = s.skipped ? "Остались только пропущенные вопросы" : "Пока вопросов нет";
      byID("resume").hidden = !s.skipped;
      byID("resume").textContent = "Вернуться к пропущенным";
      if (changed) title.focus({preventScroll:true});
      return;
    }
    if (!changed) return;
    byID("source").textContent = labels.get(card.provider) || card.provider;
    byID("question").textContent = card.question;
    byID("hint").textContent = card.hypothesis;
    byID("map").hidden = card.provider !== "location" || card.evidence !== "demo:visit-01";
    byID("options").className = card.renderer;
    byID("options").replaceChildren();
    for (const option of card.options || []) {
      const button = document.createElement("button");
      button.textContent = option.label;
      button.onclick = () => act("answer", option.id);
      byID("options").append(button);
    }
    byID("outcomes").replaceChildren();
    for (const outcome of card.outcomes || []) {
      const button = document.createElement("button");
      button.textContent = outcome.label;
      button.onclick = () => act(outcome.id);
      byID("outcomes").append(button);
    }
    byID("other").hidden = card.renderer === "binary" || card.kind === "paragraph.hashtag";
    byID("other").open = card.renderer === "text";
    byID("other").querySelector("summary").hidden = card.renderer === "text";
    byID("question").focus({preventScroll:true});
  }

  // Only keep the next excerpt in memory. It never authorizes a note read.
  async function preload(current, requestID) {
    if (!login || !current.card) return;
    prefetch = new AbortController();
    try {
      const response = await fetch("/api/preview", {
        headers:headers(), redirect:"error",
        signal:AbortSignal.any([prefetch.signal, AbortSignal.timeout(timeout)])
      });
      if (!response.ok) return;
      const data = await response.json();
      if (requestID === epoch && data.mode === "diary" && data.card?.id === current.card.id &&
          data.card.turn === current.card.turn && data.card.revision === current.card.revision) {
        current.preview = data.preview;
      }
    } catch {
      // If the optional read fails, wait for the usual confirmed response.
    }
  }

  async function send(path = "/api/session", body) {
    if (busy || (login && !key)) return;
    const requestID = ++epoch;
    prefetch?.abort();
    const previous = session;
    busy = Boolean(body);
    const root = document.querySelector(".review");
    if (login && root.hidden) {
      login.inert = true;
      byID("login-error").textContent = "Проверяем доступ и загружаем абзац…";
    }
    if (body) root.inert = true;
    const advance = login && previous?.preview &&
      ["answer", "unknown", "none", "skip", "later"].includes(body?.op);
    if (advance) {
      draw({...previous, card:previous.preview, preview:null});
      byID("pending").textContent = "Сохраняем ответ…";
    }
    byID("error").hidden = true;
    try {
      const request = body ? {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body)} : {};
      const response = await fetch(path, {...request, headers:{...request.headers, ...headers()}, redirect:"error", signal:AbortSignal.timeout(timeout)});
      if (response.status === 401 && !(login && root.hidden)) { location.replace("/"); return; }
      if (!response.ok) throw response.status;
      const next = await response.json();
      if (requestID !== epoch) return;
      if (login) {
        if (next.mode !== "diary") throw new Error();
        root.hidden = false;
        login.hidden = true;
        byID("leave").hidden = false;
      }
      root.inert = false;
      draw(next);
      retry = null;
      preload(next, requestID);
    } catch (status) {
      if (requestID !== epoch) return;
      if (login && root.hidden) {
        key = "";
        byID("login-error").textContent = status === 401 ? "Проверь ключ пилота." :
          "Не удалось загрузить дневник. Попробуй ещё раз.";
        return;
      }
      if (advance) {
        previous.preview = null;
        draw(previous);
      }
      const rejected = status === 409 || status === 400;
      retry = rejected ? () => send() : () => send(path, body);
      byID("error").querySelector("span").textContent = status === 409 ?
        "Вопрос изменился. Обнови карточку." : status === 400 ?
        "Проверь ответ." : "Нет связи с очередью. Можно повторить запрос.";
      byID("retry").textContent = rejected ? "Обновить" : "Повторить";
      byID("error").hidden = false;
    } finally {
      if (requestID === epoch) { busy = false; root.inert = false; if (login) login.inert = false; }
    }
  }

  function act(op, value = "") {
    if (!session || retry) return;
    const id = op === "undo" ? session.undo : session.card?.id || "";
    send("/api/action", {op, id, turn:session.card?.turn || 0, revision:session.card?.revision || 0, key:crypto.randomUUID(), value});
  }
  byID("retry").onclick = () => retry?.();
  for (const op of ["unknown","skip","later","undo"]) byID(op).onclick = () => act(op);
  byID("resume").onclick = () => act("continue");
  byID("custom").onsubmit = event => {
    event.preventDefault();
    if (input.value.trim()) act("text", input.value.trim());
    else input.focus();
  };
  byID("offline").onchange = e => send("/api/mock", {offline:e.target.checked});
  const refresh = () => { if (!document.hidden && !retry) send(); };
  if (login) {
    login.onsubmit = event => {
      event.preventDefault();
      key = byID("key").value.trim();
      byID("key").value = "";
      if (key) send();
    };
    byID("leave").onclick = () => location.reload();
    window.addEventListener("pagehide", () => {
      key = "";
      epoch++;
      prefetch?.abort();
      session = null;
      closeMaterial();
      byID("notes").replaceChildren();
      document.querySelector(".review").hidden = true;
    });
    window.addEventListener("pageshow", e => { if (e.persisted) location.reload(); });
  }
  document.addEventListener("visibilitychange", refresh);
  window.addEventListener("pageshow", refresh);
  setInterval(() => { if (session?.pending && !session.offline) refresh(); }, 3000);
  send();
}
