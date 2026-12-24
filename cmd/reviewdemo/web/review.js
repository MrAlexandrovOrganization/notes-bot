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
  const input = byID("custom").querySelector("input");
  let session, retry, busy = false, epoch = 0;
  const labels = new Map([["diary","Дневник"], ["location","Локации"], ["gallery","Галерея"], ["pilot","Пилот"]]);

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
    byID("context").textContent = card.context;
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
    byID("other").hidden = card.renderer === "binary";
    byID("other").open = card.renderer === "text";
    byID("other").querySelector("summary").hidden = card.renderer === "text";
    input.value = "";
    byID("question").focus({preventScroll:true});
  }

  async function send(path = "/api/session", body) {
    if (busy) return;
    const requestID = ++epoch;
    busy = Boolean(body);
    const root = document.querySelector(".review");
    if (body) root.inert = true;
    byID("error").hidden = true;
    try {
      const request = body ? {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body)} : {};
      const response = await fetch(path, {...request, signal:AbortSignal.timeout(8000)});
      if (response.status === 401) { location.replace("/"); return; }
      if (!response.ok) throw response.status;
      const next = await response.json();
      if (requestID !== epoch) return;
      root.inert = false;
      draw(next);
      retry = null;
    } catch (status) {
      if (requestID !== epoch) return;
      const rejected = status === 409 || status === 400;
      retry = rejected ? () => send() : () => send(path, body);
      byID("error").querySelector("span").textContent = status === 409 ?
        "Вопрос изменился. Обнови карточку." : status === 400 ?
        "Проверь ответ." : "Нет связи с очередью. Можно повторить запрос.";
      byID("retry").textContent = rejected ? "Обновить" : "Повторить";
      byID("error").hidden = false;
    } finally {
      if (requestID === epoch) { busy = false; root.inert = false; }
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
  document.addEventListener("visibilitychange", refresh);
  window.addEventListener("pageshow", refresh);
  setInterval(() => { if (session?.pending && !session.offline) refresh(); }, 3000);
  send();
}
