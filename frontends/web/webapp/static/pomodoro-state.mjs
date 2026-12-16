const defaultCycle = 4;
const phases = ["focus", "short", "long"];

export function initial() {
  return {
    minutes: { focus: 25, short: 5, long: 15 },
    phase: "focus",
    count: 0,
    cycle: defaultCycle,
    auto: true,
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
  // Do not turn a running or paused pre-update timer into a repeating one.
  const auto = value.auto === undefined ? !value.deadline && !value.paused : value.auto;
  if (typeof auto !== "boolean") return initial();
  return { ...value, cycle, auto };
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

function nextPhase(state) {
  if (state.phase !== "focus") return afterBreak(state);
  const count = state.count + 1;
  return { ...state, count, deadline: 0, phase: count === state.cycle ? "long" : "short" };
}

function advance(state, now) {
  let next = nextPhase(state);
  if (state.auto) {
    // Every phase boundary recurs once per cycle. Skip whole cycles after sleep,
    // then walk at most one cycle from the original deadline, without drift.
    const { focus, short, long } = state.minutes;
    const period = (state.cycle * focus + (state.cycle - 1) * short + long) * 60_000;
    let start = now - (now - state.deadline) % period;
    while (start + duration(next) <= now) {
      start += duration(next);
      next = nextPhase(next);
    }
    next.deadline = start + duration(next);
  }
  return { ...next, notice: true };
}

// Expiration wins over late clicks aimed at the previous phase.
export function transition(state, now, action, value) {
  if (state.deadline && now >= state.deadline) return advance(state, now);
  switch (action) {
    case "start":
      if (state.deadline) return state;
      return { ...state, deadline: now + remaining(state, now), paused: 0, notice: false };
    case "pause":
      if (!state.deadline) return state;
      return { ...state, paused: remaining(state, now), deadline: 0, notice: false };
    case "reset":
      return { ...state, deadline: 0, paused: 0, notice: false };
    case "skip": {
      if (state.phase === "focus") return state;
      const focus = { ...afterBreak(state), notice: false };
      return state.auto && state.deadline ? transition(focus, now, "start") : focus;
    }
    case "configure": {
      if (state.deadline || state.paused || !validMinutes(value?.minutes) || !validCycle(value.cycle)) return state;
      const { minutes, cycle, auto = state.auto } = value;
      if (typeof auto !== "boolean") return state;
      const count = Math.min(state.count, cycle);
      const phase = count === cycle ? "long" : state.phase === "focus" ? "focus" : "short";
      const configured = { ...state, minutes, cycle, auto, count, phase, notice: false };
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
