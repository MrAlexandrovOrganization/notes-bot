"use strict";

(() => {
  const form = document.querySelector("[data-workflow-editor]");
  if (!form) return;

  const draft = form.querySelector("[data-draft]");
  const model = JSON.parse(draft.value);
  const name = form.querySelector("[data-workflow-name]");
  const enabled = form.querySelector("[data-workflow-enabled]");
  const triggerKind = form.querySelector("[data-trigger-kind]");
  const triggerFields = form.querySelector("[data-trigger-fields]");
  const stepsHost = form.querySelector("[data-workflow-steps]");
  const editorStatus = form.querySelector("[data-editor-status]");
  const taskIndex = form.elements.namedItem("task_index");
  const taskText = form.elements.namedItem("task_text");
  const statuses = [
    ["1", "Открыта"],
    ["2", "Выполнена"],
    ["3", "Отклонена"],
  ];
  const weekdays = [
    ["1", "Понедельник"], ["2", "Вторник"], ["3", "Среда"], ["4", "Четверг"],
    ["5", "Пятница"], ["6", "Суббота"], ["7", "Воскресенье"],
  ];
  const stepKinds = [
    ["createTask", "Создать задачу"],
    ["createReminder", "Создать уведомление"],
    ["waitSeconds", "Подождать"],
    ["branch", "Если / иначе"],
  ];
  const months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  const maxSteps = 48;
  const maxDepth = 6;
  let nextFieldID = 0;
  let taskLookup;
  let dragged;
  const conditionLookups = new Map();
  model.steps ??= [];

  const el = (tag, className = "", text = "") => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text) node.textContent = text;
    return node;
  };
  const button = (text, action, className = "workflow-button") => {
    const node = el("button", className, text);
    node.type = "button";
    node.addEventListener("click", action);
    return node;
  };
  const option = (value, label) => new Option(label, value);
  const select = (options, value, change) => {
    const node = el("select");
    node.append(...options.map(([key, label]) => option(key, label)));
    node.value = value;
    node.addEventListener("change", () => change(node.value));
    return node;
  };
  const input = (type, value, change, attrs = {}) => {
    const node = el("input");
    node.type = type;
    Object.assign(node, attrs);
    node.value = value;
    node.addEventListener("input", () => change(type === "number" ? node.valueAsNumber || 0 : node.value));
    return node;
  };
  const field = (label, node) => {
    const wrapper = el("div", "workflow-field");
    const caption = el("label", "", label);
    node.id = `workflow-field-${++nextFieldID}`;
    caption.htmlFor = node.id;
    wrapper.append(caption, node);
    return wrapper;
  };
  const toISO = (value = "") => {
    const [day, month, year] = value.split("-");
    const index = months.indexOf(month);
    return index < 0 ? "" : `${year}-${String(index + 1).padStart(2, "0")}-${day}`;
  };
  const toNotesDate = (value = "") => {
    const [year, month, day] = value.split("-");
    const abbreviated = months[Number(month) - 1];
    return abbreviated && year && day ? `${day}-${abbreviated}-${year}` : "";
  };
  const kindOf = (step) => stepKinds.find(([kind]) => Object.hasOwn(step, kind))?.[0];
  const labelOf = (step) => stepKinds.find(([key]) => key === kindOf(step))?.[1] ?? "Шаг";
  const producesTask = (step) => kindOf(step) === "createTask" || step.createReminder?.createTask === true;

  function taskOptionLabel(tasks) {
    const counts = new Map();
    for (const task of tasks) counts.set(task.text, (counts.get(task.text) ?? 0) + 1);
    return (task) => counts.get(task.text) > 1 ? `${task.text} · задача №${task.index + 1}` : task.text;
  }

  function targetStatusField(task) {
    return field("Новый статус", select(statuses, String(task.targetStatus), (value) => { task.targetStatus = Number(value); }));
  }

  function restoreSourceChoice(picker, value, missingLabel) {
    if (value && !Array.from(picker.options).some((item) => item.value === value)) {
      picker.add(option(value, missingLabel));
    }
    picker.value = value || "";
    picker.required = true;
  }

  function identifyDuplicateSources(picker) {
    const choices = Array.from(picker.options).filter((item) => item.value);
    const counts = new Map();
    for (const item of choices) counts.set(item.text, (counts.get(item.text) ?? 0) + 1);
    for (const item of choices) {
      if (counts.get(item.text) > 1) item.text = `${item.text} · №${item.value}`;
    }
  }

  function renderReminderTrigger(task) {
    const source = el("select");
    source.append(form.querySelector("[data-reminder-source-options]").content.cloneNode(true));
    identifyDuplicateSources(source);
    restoreSourceChoice(source, task.reminderId, "Сохранённое уведомление недоступно");
    source.addEventListener("change", () => { task.reminderId = source.value; });
    const occurrenceFields = el("div");
    const occurrenceKind = task.occurrence?.date ? "date" : task.occurrence?.weekday ? "weekday" : "";
    const occurrence = select([["", "Любой экземпляр"], ["date", "Конкретная дата"], ["weekday", "День недели"]], occurrenceKind, (value) => {
      delete task.occurrence;
      if (value === "date") task.occurrence = {date: form.dataset.today || ""};
      if (value === "weekday") task.occurrence = {weekday: 0};
      renderOccurrence();
    });
    function renderOccurrence() {
      occurrenceFields.replaceChildren();
      occurrenceFields.hidden = !occurrence.value;
      if (occurrence.value === "date") {
        occurrenceFields.append(field("Дата задачи", input("date", task.occurrence.date, (value) => {
          task.occurrence.date = value;
        }, {required: true})));
      } else if (occurrence.value === "weekday") {
        const weekday = select([["", "Выберите день недели"], ...weekdays], String(task.occurrence.weekday || ""), (value) => {
          task.occurrence.weekday = Number(value);
        });
        weekday.required = true;
        occurrenceFields.append(field("День недели", weekday));
      }
    }
    renderOccurrence();
    triggerFields.append(field("Уведомление с задачей", source), field("Какой экземпляр задачи", occurrence), occurrenceFields, targetStatusField(task));
  }

  function renderWorkflowTaskTrigger(task) {
    const sourceTemplate = form.querySelector("[data-workflow-source-options]");
    const groups = new Map(Array.from(sourceTemplate.content.querySelectorAll("optgroup"), (group) => [group.dataset.workflowId, group]));
    const prompt = sourceTemplate.hasAttribute("data-unavailable") ? "Не удалось загрузить сценарии" :
      groups.size ? "Выберите сценарий" : "Нет других сценариев, которые создают задачи";
    const steps = el("select");
    const workflows = select([["", prompt], ...Array.from(groups, ([id, group]) => [id, group.label])], "", (value) => {
      task.workflowId = value;
      task.stepId = "";
      renderStepsForSource();
    });
    identifyDuplicateSources(workflows);
    restoreSourceChoice(workflows, task.workflowId, "Сохранённый сценарий недоступен");
    function renderStepsForSource() {
      steps.replaceChildren(option("", "Выберите шаг с задачей"));
      const group = groups.get(workflows.value);
      if (group) {
        for (const item of group.querySelectorAll("option")) steps.add(item.cloneNode(true));
      }
      steps.disabled = !workflows.value;
      restoreSourceChoice(steps, task.stepId, "Сохранённый шаг недоступен");
    }
    steps.addEventListener("change", () => { task.stepId = steps.value; });
    renderStepsForSource();
    triggerFields.append(field("Сценарий-источник", workflows), field("Шаг, который создаёт задачу", steps), targetStatusField(task));
  }

  function renderTrigger() {
    taskLookup?.abort();
    triggerFields.replaceChildren();
    const trigger = model.trigger;
    if (trigger?.place) {
      const place = trigger.place;
      const picker = el("select");
      picker.append(form.querySelector("[data-place-options]").content.cloneNode(true));
      if (place.placeId && !Array.from(picker.options).some((item) => item.value === place.placeId)) {
        picker.add(option(place.placeId, "Сохранённое место недоступно"));
      }
      picker.value = place.placeId ?? "";
      picker.required = true;
      picker.addEventListener("change", () => { place.placeId = picker.value; });
      const transition = select([["enter", "Пришёл"], ["exit", "Ушёл"]], place.transition, (value) => { place.transition = value; });
      triggerFields.append(field("Место", picker), field("Переход", transition));
    }
    if (trigger?.taskStatus) {
      const task = trigger.taskStatus;
      const picker = el("select");
      const feedback = el("p", "notes-subtle");
      picker.required = true;
      feedback.setAttribute("role", "status");
      const date = input("date", toISO(task.date), (value) => {
        task.date = toNotesDate(value);
        task.taskId = "";
        taskIndex.value = "";
        taskText.value = "";
        void loadTasks(task, picker, feedback, value);
      }, {required: true});
      triggerFields.append(field("Дата задачи", date), field("Задача", picker), feedback, targetStatusField(task));
      void loadTasks(task, picker, feedback, date.value);
    }
    if (trigger?.reminderTaskStatus) renderReminderTrigger(trigger.reminderTaskStatus);
    if (trigger?.workflowTaskStatus) renderWorkflowTaskTrigger(trigger.workflowTaskStatus);
  }

  async function loadTasks(trigger, picker, feedback, date) {
    taskLookup?.abort();
    picker.onchange = null;
    picker.replaceChildren(option("", "Выберите задачу"));
    feedback.textContent = "";
    if (!date) return;
    const abort = new AbortController();
    taskLookup = abort;
    feedback.textContent = "Загрузка задач…";
    try {
      const params = new URLSearchParams({date});
      const response = await fetch(`/automations/workflows/tasks?${params}`, {signal: abort.signal});
      if (!response.ok) throw new Error("task lookup failed");
      const data = await response.json();
      if (abort.signal.aborted) return;
      trigger.date = data.date;
      const label = taskOptionLabel(data.tasks);
      for (const [position, task] of data.tasks.entries()) {
        picker.add(option(String(position), label(task)));
        if ((trigger.taskId && trigger.taskId === task.id) ||
            (!trigger.taskId && taskIndex.value === String(task.index) && taskText.value === task.text)) {
          picker.value = String(position);
        }
      }
      picker.onchange = () => {
        const task = picker.value === "" ? null : data.tasks[Number(picker.value)];
        trigger.taskId = task?.id ?? "";
        taskIndex.value = task && !task.id ? String(task.index) : "";
        taskText.value = task && !task.id ? task.text : "";
      };
      if (picker.value !== "") {
        feedback.textContent = "";
      } else if (trigger.taskId || taskIndex.value !== "") {
        feedback.textContent = "Сохранённая задача недоступна. Выберите задачу заново.";
      } else {
        feedback.textContent = data.tasks.length ? "" : "На эту дату задач нет.";
      }
    } catch (error) {
      if (!abort.signal.aborted) feedback.textContent = "Не удалось загрузить задачи. Попробуйте выбрать дату ещё раз.";
    }
  }

  function fetchConditionTaskOptions(date) {
    if (!conditionLookups.has(date)) {
      const params = new URLSearchParams({date, include: "planned"});
      const request = fetch(`/automations/workflows/tasks?${params}`).then((response) => {
        if (!response.ok) throw new Error("task lookup failed");
        return response.json();
      }).finally(() => conditionLookups.delete(date));
      conditionLookups.set(date, request);
    }
    return conditionLookups.get(date);
  }

  function clearConditionTaskChoice(task) {
    delete task.taskId;
    delete task.reminderId;
    delete task.taskLabel;
  }

  function conditionTaskPicker(fields, task) {
    let revision = 0;
    let tracking;
    const plannedHint = "До появления задачи результат этого условия — «нет».";
    const picker = el("select");
    picker.required = true;
    const feedback = el("p", "notes-subtle workflow-task-status");
    feedback.setAttribute("role", "status");
    const date = input("date", toISO(task.date) || form.dataset.today || "", () => {
      clearConditionTaskChoice(task);
      task.date = toNotesDate(date.value);
      void load();
    }, {required: true});
    fields.append(field("Дата задачи", date), field("Задача", picker), feedback);

    function showSavedChoice() {
      if (!task.taskId && !task.reminderId) return;
      const label = task.taskLabel || (task.reminderId ? "Задача из уведомления" : "Задача");
      picker.add(option("saved", `${label} (сохранённый выбор)`));
      picker.value = "saved";
    }

    async function load() {
      const current = ++revision;
      tracking?.abort();
      picker.onchange = null;
      picker.setCustomValidity("");
      picker.replaceChildren(option("", "Выберите задачу"));
      showSavedChoice();
      feedback.textContent = "";
      if (!date.value) return;
      feedback.textContent = "Загрузка задач…";
      try {
        const data = await fetchConditionTaskOptions(date.value);
        if (current !== revision || !picker.isConnected) return;
        const choices = new Map();
        picker.replaceChildren(option("", "Выберите задачу"));
        const optionGroups = [
          {label: "Задачи за день", tasks: data.tasks, format: taskOptionLabel(data.tasks)},
          {label: "Запланированные задачи", tasks: data.planned ?? [], format: (item) => `${item.title} · ${item.fire_time}`},
        ];
        for (const {label, tasks, format} of optionGroups) {
          if (!tasks.length) continue;
          const group = el("optgroup");
          group.label = label;
          for (const item of tasks) {
            const value = String(choices.size + 1);
            choices.set(value, item);
            group.append(option(value, format(item)));
          }
          picker.append(group);
        }
        const saved = [...choices].find(([, item]) => (item.id && item.id === task.taskId) ||
          (item.reminder_id && item.reminder_id === task.reminderId));
        if (saved) picker.value = saved[0];
        else showSavedChoice();
        const warning = data.planned_unavailable ? "Не удалось загрузить запланированные задачи." : "";
        feedback.textContent = warning;
        if (task.reminderId) feedback.textContent = plannedHint;
        else if (!warning && !choices.size && !picker.value) feedback.textContent = "На эту дату задач нет.";
        picker.onchange = () => {
          tracking?.abort();
          picker.setCustomValidity("");
          feedback.textContent = warning;
          if (picker.value === "saved") return;
          picker.querySelector('option[value="saved"]')?.remove();
          clearConditionTaskChoice(task);
          const selected = choices.get(picker.value);
          if (!selected) return;
          task.date = data.date;
          if (selected.reminder_id) {
            task.reminderId = selected.reminder_id;
            task.taskLabel = selected.title;
            feedback.textContent = plannedHint;
          } else if (selected.id) {
            task.taskId = selected.id;
            task.taskLabel = selected.text;
          } else {
            void track(selected, data.date, warning);
          }
        };
      } catch {
        if (current === revision && picker.isConnected) feedback.textContent = "Не удалось загрузить задачи. Попробуйте выбрать дату ещё раз.";
      }
    }

    async function track(item, selectedDate, warning) {
      const abort = new AbortController();
      tracking = abort;
      const pending = "Подождите, задача ещё выбирается.";
      picker.setCustomValidity(pending);
      feedback.textContent = pending;
      try {
        const body = new URLSearchParams({date: selectedDate, index: String(item.index), expected: item.text});
        const response = await fetch("/automations/workflows/tasks/track", {method: "POST", body, signal: abort.signal});
        if (!response.ok) throw new Error("task tracking failed");
        const tracked = await response.json();
        if (abort.signal.aborted || !picker.isConnected) return;
        picker.setCustomValidity("");
        task.date = tracked.date;
        task.taskId = tracked.id;
        task.taskLabel = tracked.text;
        feedback.textContent = warning;
      } catch {
        if (abort.signal.aborted || !picker.isConnected) return;
        picker.value = "";
        picker.setCustomValidity("");
        feedback.textContent = "Задача изменилась или недоступна. Выберите её заново.";
      }
    }

    void load();
    return () => { revision++; tracking?.abort(); };
  }

  function listIndex() {
    const result = [];
    function visit(steps, label, ancestors, path, inherited) {
      const info = {steps, label, ancestors, path, before: new Map()};
      result.push(info);
      const available = new Map(inherited);
      for (const [index, step] of steps.entries()) {
        const position = path ? `${path}.${index + 1}` : String(index + 1);
        info.before.set(step.id, new Map(available));
        if (producesTask(step)) {
          available.set(step.id, {step, position});
        }
        if (step.branch) {
          const parentSteps = [...ancestors, step.id];
          step.branch.thenSteps ??= [];
          step.branch.elseSteps ??= [];
          visit(step.branch.thenSteps, `Шаг ${position} → Если да`, parentSteps, `${position}.да`, available);
          visit(step.branch.elseSteps, `Шаг ${position} → Иначе`, parentSteps, `${position}.иначе`, available);
        }
      }
    }
    visit(model.steps, "Основной список", [], "", []);
    return result;
  }

  function stepLayers(step) {
    if (!step.branch) return 1;
    const children = [...step.branch.thenSteps, ...step.branch.elseSteps];
    return 1 + Math.max(1, ...children.map(stepLayers));
  }

  function canMove(step, destination) {
    return !destination.ancestors.includes(step.id) && destination.ancestors.length + stepLayers(step) <= maxDepth;
  }

  function moveStep(id, destination, before = "") {
    if (before === id) return;
    const sources = listIndex();
    const source = sources.find((item) => item.steps.some((step) => step.id === id));
    const from = source?.steps.findIndex((step) => step.id === id) ?? -1;
    if (from < 0 || !canMove(source.steps[from], destination)) return;
    const [step] = source.steps.splice(from, 1);
    const to = before ? destination.steps.findIndex((other) => other.id === before) : -1;
    destination.steps.splice(to < 0 ? destination.steps.length : to, 0, step);
    renderSteps(id, "Шаг перемещён.");
  }

  function dragTarget(node, destination, before = "") {
    node.addEventListener("dragover", (event) => {
      if (!dragged) return;
      event.stopPropagation();
      if (dragged.id === before || !canMove(dragged, destination)) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "move";
      node.classList.add("workflow-drop-target");
    });
    node.addEventListener("dragleave", (event) => {
      if (!node.contains(event.relatedTarget)) node.classList.remove("workflow-drop-target");
    });
    node.addEventListener("drop", (event) => {
      if (!dragged) return;
      event.preventDefault();
      event.stopPropagation();
      moveStep(dragged.id, destination, before);
      clearDrag();
    });
  }

  function clearDrag() {
    dragged = undefined;
    stepsHost.querySelectorAll(".workflow-drop-target").forEach((node) => node.classList.remove("workflow-drop-target"));
  }

  function newStep(kind) {
    const values = {
      createTask: "",
      createReminder: {title: ""},
      waitSeconds: 600,
      branch: {condition: newGroup(), thenSteps: [], elseSteps: []},
    };
    return {id: crypto.randomUUID(), [kind]: values[kind]};
  }

  function renderSteps(focusID = "", announce = "") {
    const lists = listIndex();
    const stepCount = lists.reduce((count, item) => count + item.steps.length, 0);
    const byArray = new Map(lists.map((item) => [item.steps, item]));

    function renderList(steps) {
      const list = byArray.get(steps);
      const box = el("div", "workflow-list");
      const ordered = el("ol", "workflow-steps");
      for (const [index, step] of steps.entries()) {
        const row = el("li", "workflow-step");
        row.dataset.stepId = step.id;
        row.tabIndex = -1;
        dragTarget(row, list, step.id);
        const header = el("div", "workflow-step-header");
        const grip = el("span", "workflow-grip", "⠿");
        grip.draggable = true;
        grip.setAttribute("aria-hidden", "true");
        grip.addEventListener("dragstart", (event) => {
          dragged = step;
          event.dataTransfer.setData("text/plain", step.id);
          event.dataTransfer.effectAllowed = "move";
        });
        grip.addEventListener("dragend", clearDrag);
        const title = el("h3", "", labelOf(step));
        const controls = el("div", "workflow-step-controls");
        const up = button("↑", () => moveStep(step.id, list, steps[index - 1]?.id));
        const down = button("↓", () => moveStep(step.id, list, steps[index + 2]?.id));
        up.setAttribute("aria-label", "Переместить шаг выше");
        down.setAttribute("aria-label", "Переместить шаг ниже");
        up.disabled = index === 0;
        down.disabled = index === steps.length - 1;
        const remove = button("×", () => {
          steps.splice(index, 1);
          renderSteps(steps[index]?.id ?? steps[index - 1]?.id, "Шаг удалён.");
        });
        remove.setAttribute("aria-label", "Удалить шаг");
        controls.append(up, down, remove);
        header.append(grip, title, controls);
        row.append(header);
        const fields = el("div", "workflow-fields");
        if (kindOf(step) === "branch") {
          const branch = step.branch;
          branch.condition ??= newGroup();
          const conditionBox = el("fieldset", "workflow-condition-box");
          conditionBox.append(el("legend", "", "Условия"));
          const condition = el("div");
          const render = () => condition.replaceChildren(renderCondition(branch.condition, list.before.get(step.id), 0));
          render();
          conditionBox.append(condition);
          fields.append(conditionBox);
          for (const [label, branchSteps] of [["Если да", branch.thenSteps], ["Иначе", branch.elseSteps]]) {
            const group = el("fieldset", "workflow-branch");
            group.append(el("legend", "", label), renderList(branchSteps));
            fields.append(group);
          }
        } else {
          renderAction(fields, step);
        }
        row.append(fields);
        const destinations = lists.filter((entry) => entry !== list && canMove(step, entry));
        if (destinations.length) {
          const values = [["", "Переместить в…"], ...destinations.map((entry) => [String(lists.indexOf(entry)), entry.label])];
          const move = select(values, "", (value) => {
            if (value !== "") moveStep(step.id, lists[Number(value)]);
          });
          move.className = "workflow-move";
          move.setAttribute("aria-label", "Переместить шаг в другой список");
          row.append(move);
        }
        ordered.append(row);
      }
      box.append(ordered);
      const addRow = el("div", "workflow-add");
      const kinds = list.ancestors.length >= maxDepth - 1 ? stepKinds.filter(([kind]) => kind !== "branch") : stepKinds;
      const selectKind = select([["", "Тип шага"], ...kinds], "", () => { add.disabled = selectKind.value === ""; });
      selectKind.setAttribute("aria-label", "Тип нового шага");
      selectKind.disabled = stepCount >= maxSteps;
      const add = button("Добавить шаг", () => {
        if (!selectKind.value) return;
        const step = newStep(selectKind.value);
        steps.push(step);
        renderSteps(step.id, "Шаг добавлен.");
      }, "notes-secondary");
      add.disabled = true;
      addRow.append(selectKind, add);
      dragTarget(addRow, list);
      box.append(addRow);
      return box;
    }

    stepsHost.replaceChildren(renderList(model.steps));
    if (announce) editorStatus.textContent = announce;
    if (focusID) stepsHost.querySelector(`[data-step-id="${CSS.escape(focusID)}"]`)?.focus();
  }

  function renderAction(fields, step) {
    switch (kindOf(step)) {
      case "createTask":
        fields.append(field("Название задачи", input("text", step.createTask, (value) => {
          step.createTask = value;
          updateResultLabels(step);
        }, {required: true, maxLength: 500})));
        break;
      case "createReminder": {
        const reminder = step.createReminder;
        const title = input("text", reminder.title ?? "", (value) => {
          reminder.title = value;
          updateResultLabels(step);
        }, {required: true, maxLength: 500});
        const task = el("input");
        task.type = "checkbox";
        task.checked = reminder.createTask ?? false;
        task.dataset.resultToggle = step.id;
        task.addEventListener("change", () => {
          reminder.createTask = task.checked;
          renderSteps();
          stepsHost.querySelector(`[data-result-toggle="${CSS.escape(step.id)}"]`)?.focus();
        });
        const toggle = el("label", "workflow-check");
        toggle.append(task, "При срабатывании также создать задачу");
        fields.append(field("Текст уведомления", title), toggle);
        if (reminder.delayMinutes > 0) {
          const existingDelay = el("div", "workflow-toolbar");
          existingDelay.append(el("p", "notes-subtle", `Уведомление сработает через ${reminder.delayMinutes} мин.`));
          existingDelay.append(button("Срабатывать сразу", () => {
            delete reminder.delayMinutes;
            existingDelay.remove();
            title.focus();
            editorStatus.textContent = "Задержка снята. Для паузы перед уведомлением добавьте шаг «Подождать».";
          }));
          fields.append(existingDelay);
        }
        break;
      }
      case "waitSeconds": {
        let factor = step.waitSeconds % 60 === 0 ? 60 : 1;
        const duration = input("number", step.waitSeconds / factor, (value) => { step.waitSeconds = value * factor; }, {
          min: 1, max: 2592000 / factor, required: true,
        });
        const unit = select([["60", "Минуты"], ["1", "Секунды"]], String(factor), (value) => {
          const previousFactor = factor;
          factor = Number(value);
          duration.max = String(2592000 / factor);
          if (step.waitSeconds % factor !== 0) {
            duration.value = "";
            step.waitSeconds = 0;
          } else if (previousFactor !== factor) {
            duration.value = String(step.waitSeconds / factor);
          }
        });
        const pair = el("div", "workflow-duration");
        pair.append(field("Длительность", duration), field("Единицы", unit));
        fields.append(pair);
        break;
      }
    }
  }

  function resultLabel(step, position) {
    const source = step.createReminder ? "из уведомления в шаге" : "из шага";
    const title = step.createReminder?.title ?? step.createTask;
    return `Задача ${source} ${position}${title ? ` · ${title}` : ""}`;
  }

  function updateResultLabels(step) {
    for (const entry of stepsHost.querySelectorAll("[data-result-id]")) {
      if (entry.dataset.resultId === step.id) entry.textContent = resultLabel(step, entry.dataset.position);
    }
  }

  function newGroup() {
    return {group: {conditions: [{task: {status: 1}}]}};
  }

  function renderCondition(node, available, depth, remove) {
    const container = el("div", "workflow-condition");
    const editor = el("div", "workflow-fields");
    const row = el("div", "workflow-condition-header");
    if (remove) {
      const removeButton = button("×", remove);
      removeButton.setAttribute("aria-label", "Удалить условие");
      row.append(removeButton);
    }
    if (node.group) {
      const group = node.group;
      group.conditions ??= [];
      const mode = select([["all", "Все условия (И)"], ["any", "Любое условие (ИЛИ)"]], group.any ? "any" : "all", (value) => { group.any = value === "any"; });
      mode.setAttribute("aria-label", "Как проверять группу");
      row.prepend(mode);
      const children = el("div", "workflow-condition-children");
      const renderChildren = () => {
        children.replaceChildren(...group.conditions.map((condition, index) => renderCondition(condition, available, depth + 1, () => {
          group.conditions.splice(index, 1);
          renderChildren();
        })));
      };
      renderChildren();
      editor.append(children);
      const add = el("div", "workflow-condition-add");
      add.append(button("Добавить условие", () => {
        group.conditions.push({task: {status: 1}});
        renderChildren();
      }));
      if (depth + 2 < maxDepth) {
        add.append(button("Добавить группу", () => {
          group.conditions.push(newGroup());
          renderChildren();
        }));
      }
      editor.append(add);
    } else {
      node.task ??= {status: 1};
      const task = node.task;
      const legacySource = "legacy-title";
      const byLegacyTitle = Object.hasOwn(task, "text");
      const savedSource = task.createdByStep ?? (byLegacyTitle ? legacySource : "");
      const options = [["", "Задача по дате"], ...Array.from(available, ([id, item]) => [id, resultLabel(item.step, item.position)])];
      if (byLegacyTitle) options.push([legacySource, "Сохранённое условие по названию"]);
      if (task.createdByStep && !available.has(task.createdByStep)) options.push([task.createdByStep, "Шаг сейчас недоступен"]);
      const source = select(options, savedSource, (value) => {
        clearConditionTaskChoice(task);
        delete task.date;
        delete task.text;
        source.querySelector(`option[value="${legacySource}"]`)?.remove();
        if (value) {
          task.createdByStep = value;
        } else {
          delete task.createdByStep;
        }
        renderTaskFields();
      });
      for (const item of source.options) {
        const result = available.get(item.value);
        if (!result) continue;
        item.dataset.resultId = item.value;
        item.dataset.position = result.position;
      }
      row.prepend(field("Источник", source));
      const taskFields = el("div", "workflow-fields");
      let cleanup;
      function renderTaskFields() {
        cleanup?.();
        taskFields.replaceChildren();
        if (source.value === legacySource) {
          const text = input("text", task.text ?? "", (value) => { task.text = value; }, {required: true, maxLength: 500});
          const date = input("date", toISO(task.date), (value) => { task.date = toNotesDate(value); });
          taskFields.append(field("Точное название задачи", text), field("Дата задачи (пусто — текущий день Notes)", date));
        } else if (!task.createdByStep) {
          cleanup = conditionTaskPicker(taskFields, task);
        } else if (!available.has(task.createdByStep)) {
          taskFields.append(el("p", "workflow-warning", "Задача из этого шага может ещё не существовать."));
        } else if (available.get(task.createdByStep).step.createReminder) {
          taskFields.append(el("p", "notes-subtle", "Проверяется задача из уведомления этого запуска. До её появления результат — «нет»."));
        }
        const status = select(statuses, String(task.status), (value) => { task.status = Number(value); });
        taskFields.append(field("Ожидаемый статус", status));
      }
      renderTaskFields();
      editor.append(taskFields);
    }
    container.append(row, editor);
    return container;
  }

  name.value = model.name ?? "";
  enabled.checked = model.enabled ?? false;
  triggerKind.value = Object.keys(model.trigger ?? {})[0] ?? "";
  triggerKind.addEventListener("change", () => {
    taskIndex.value = "";
    taskText.value = "";
    if (triggerKind.value === "place") {
      model.trigger = {place: {placeId: "", transition: "enter"}};
    } else if (triggerKind.value === "taskStatus") {
      model.trigger = {taskStatus: {date: toNotesDate(form.dataset.today), taskId: "", targetStatus: 2}};
    } else if (triggerKind.value === "reminderTaskStatus") {
      model.trigger = {reminderTaskStatus: {reminderId: "", targetStatus: 2}};
    } else if (triggerKind.value === "workflowTaskStatus") {
      model.trigger = {workflowTaskStatus: {workflowId: "", stepId: "", targetStatus: 2}};
    } else {
      delete model.trigger;
    }
    renderTrigger();
  });
  form.addEventListener("submit", () => {
    model.name = name.value;
    model.enabled = enabled.checked;
    draft.value = JSON.stringify(model);
  });
  renderTrigger();
  renderSteps();
  form.hidden = false;
})();
