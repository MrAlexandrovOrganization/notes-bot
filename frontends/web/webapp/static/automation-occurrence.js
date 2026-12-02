"use strict";

(() => {
  const occurrence = document.getElementById("automation-occurrence");
  const row = document.getElementById("automation-occurrence-date");
  const date = row.querySelector("input");
  function updateDateField() {
    const exact = occurrence.value === "date";
    row.hidden = !exact;
    date.disabled = !exact;
    date.required = exact;
  }
  occurrence.addEventListener("change", updateDateField);
  updateDateField();
})();
