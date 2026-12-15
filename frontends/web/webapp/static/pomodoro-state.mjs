const defaultCycle = 4;
const phases = ["focus", "short", "long"];

export function initial() {
  return {
    minutes: { focus: 25, short: 5, long: 15 },
    phase: "focus",
    count: 0,
    cycle: defaultCycle,
    deadline: 0,
    paused: 0,
    notice: false,
    notifications: false,
  };
}

function validMinutes(minutes) {
  return phases.every((key) => Number.isInteger(minutes?.[key]) && minutes[key] >= 1 && minutes[key] <= 120);
}

function validCycle(cycle) {
  return Number.isInteger(cycle) && cycle >= 1 && cycle <= 12;
}

export function restore(value) {
  // Before the cycle length was editable, all saved timers used four intervals.
  const cycle = value?.cycle === undefined ? defaultCycle : value.cycle;
  if (!validMinutes(value?.minutes) || !phases.includes(value.phase) ||
      !validCycle(cycle) || !Number.isInteger(value.count) || value.count < 0 || value.count > cycle ||
      (value.phase === "long") !== (value.count === cycle) || (value.phase === "short" && !value.count) ||
      !Number.isSafeInteger(value.deadline) || value.deadline < 0 ||
      !Number.isSafeInteger(value.paused) || value.paused < 0 || value.paused > duration(value) ||
      (value.deadline && value.paused) || typeof value.notice !== "boolean" ||
      typeof value.notifications !== "boolean") return initial();
  return { ...value, cycle };
}

export function duration(state) {
  return state.minutes[state.phase] * 60_000;
}

export function remaining(state, now) {
  return state.deadline ? Math.max(0, Math.min(duration(state), state.deadline - now)) : state.paused || duration(state);
}

export function formatTime(ms) {
  const seconds = Math.ceil(ms / 1000);
  return [Math.floor(seconds / 60), seconds % 60].map((n) => String(n).padStart(2, "0")).join(":");
}

function afterBreak(state) {
  return { ...state, deadline: 0, paused: 0, phase: "focus", count: state.count % state.cycle };
}

// Expiration wins over late clicks. A new phase always waits for an explicit start.
export function transition(state, now, action, value) {
  if (state.deadline && now >= state.deadline) {
    if (state.phase !== "focus") return { ...afterBreak(state), notice: true };
    const count = state.count + 1;
    return { ...state, count, deadline: 0, phase: count === state.cycle ? "long" : "short", notice: true };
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
    case "configure": {
      if (state.deadline || state.paused || !validMinutes(value?.minutes) || !validCycle(value.cycle)) return state;
      const { minutes, cycle } = value;
      const count = Math.min(state.count, cycle);
      const phase = count === cycle ? "long" : state.phase === "focus" ? "focus" : "short";
      const configured = { ...state, minutes, cycle, count, phase, notice: false };
      return value.start ? transition(configured, now, "start") : configured;
    }
    case "notifications":
      return { ...state, notifications: value };
    case "dismiss":
      return { ...state, notice: false };
    default:
      return state;
  }
}
