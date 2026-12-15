const phases = ["focus", "short", "long"];

export function initial() {
  return {
    minutes: { focus: 25, short: 5, long: 15 },
    phase: "focus",
    count: 0,
    deadline: 0,
    paused: 0,
    notice: false,
    notifications: false,
  };
}

function validMinutes(minutes) {
  return phases.every((key) => Number.isInteger(minutes?.[key]) && minutes[key] >= 1 && minutes[key] <= 120);
}

export function restore(value) {
  if (!validMinutes(value?.minutes) || !phases.includes(value.phase) ||
      !Number.isInteger(value.count) || value.count < 0 || value.count > 4 ||
      (value.phase === "long") !== (value.count === 4) || (value.phase === "short" && !value.count) ||
      !Number.isSafeInteger(value.deadline) || value.deadline < 0 ||
      !Number.isSafeInteger(value.paused) || value.paused < 0 || value.paused > duration(value) ||
      (value.deadline && value.paused) || typeof value.notice !== "boolean" ||
      typeof value.notifications !== "boolean") return initial();
  return value;
}

export function duration(state) {
  return state.minutes[state.phase] * 60_000;
}

export function remaining(state, now) {
  return state.deadline ? Math.max(0, state.deadline - now) : state.paused || duration(state);
}

export function formatTime(ms) {
  const seconds = Math.ceil(ms / 1000);
  return [Math.floor(seconds / 60), seconds % 60].map((n) => String(n).padStart(2, "0")).join(":");
}

function afterBreak(state) {
  return { ...state, deadline: 0, paused: 0, phase: "focus", count: state.count % 4 };
}

// Expiration wins over late clicks. A new phase always waits for an explicit start.
export function transition(state, now, action, value) {
  if (state.deadline && now >= state.deadline) {
    if (state.phase !== "focus") return { ...afterBreak(state), notice: true };
    const count = state.count + 1;
    return { ...state, count, deadline: 0, phase: count === 4 ? "long" : "short", notice: true };
  }
  switch (action) {
    case "start":
      if (state.deadline) return state;
      return { ...state, deadline: now + remaining(state, now), paused: 0, notice: false };
    case "pause":
      if (!state.deadline) return state;
      return { ...state, paused: remaining(state, now), deadline: 0 };
    case "reset":
      return { ...state, deadline: 0, paused: 0, notice: false };
    case "skip":
      if (state.phase === "focus") return state;
      return { ...afterBreak(state), notice: false };
    case "minutes":
      if (state.deadline || state.paused || !validMinutes(value)) return state;
      return { ...state, minutes: value };
    case "notifications":
      return { ...state, notifications: value };
    case "dismiss":
      return { ...state, notice: false };
    default:
      return state;
  }
}
