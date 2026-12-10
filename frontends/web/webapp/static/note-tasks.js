"use strict";

document.addEventListener("change", async (event) => {
  const checkbox = event.target.closest("input[data-note-task]");
  if (!checkbox) return;
  const note = checkbox.closest("[data-note-path]");
  if (!note) return;
  checkbox.disabled = true;
  const error = document.getElementById("form-error");
  try {
    const response = await fetch("/notes/task", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        note: note.dataset.notePath,
        line: checkbox.dataset.noteTask,
        occurrence: Number(checkbox.dataset.occurrence),
        count: Number(checkbox.dataset.count),
      }),
    });
    if (!response.ok) throw new Error(await response.text());
    location.reload();
  } catch (failure) {
    checkbox.checked = !checkbox.checked;
    checkbox.disabled = false;
    if (error) error.textContent = failure.message || "Не удалось сохранить задачу.";
  }
});
