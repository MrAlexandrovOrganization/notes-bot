import { test } from "node:test";
import assert from "node:assert/strict";
import { initial, restore, transition, duration, remaining, formatTime } from "../webapp/static/pomodoro-state.mjs";

test("four completed focus intervals, with manual starts and one long break", () => {
  let state = initial();
  let time = 1;
  for (let i = 1; i <= 4; i++) {
    assert.equal(state.phase, "focus");
    assert.equal(duration(state), 25 * 60_000);
    state = transition(state, time, "start");
    time = state.deadline;
    state = transition(state, time, "pause");
    assert.equal(state.phase, i === 4 ? "long" : "short");
    assert.equal(state.count, i);
    assert.equal(state.notice, true);
    assert.equal(state.deadline, 0);
    assert.equal(duration(state), (i === 4 ? 15 : 5) * 60_000);
    assert.equal(transition(state, time + 86_400_000), state);
    state = transition(state, time, "start");
    assert.equal(state.notice, false);
    time = state.deadline;
    state = transition(state, time);
  }
  assert.equal(state.count, 0);
  assert.equal(state.phase, "focus");
});

test("pause retains milliseconds across reload and reset gives no credit", () => {
  const running = transition(initial(), 200, "start");
  const paused = restore(JSON.parse(JSON.stringify(transition(running, 401, "pause"))));
  assert.equal(remaining(paused, 1e9), 25 * 60_000 - 201);
  assert.equal(formatTime(remaining(paused, 1e9)), "25:00");
  const resumed = transition(paused, 1e9, "start");
  assert.equal(formatTime(remaining(resumed, resumed.deadline - 1)), "00:01");
  const reset = transition(resumed, resumed.deadline - 1, "reset");
  assert.deepEqual(transition(reset, resumed.deadline), initial());
});

test("late reload credits one focus, skipping breaks never credits a focus", () => {
  const running = transition(initial(), 100, "start");
  const done = transition(restore(running), 1e9);
  assert.equal(transition(restore(done), 2e9).count, 1);
  const skipped = transition(transition(done, 1e9, "start"), 1e9 + 1, "skip");
  assert.deepEqual(skipped, { ...initial(), count: 1 });
  assert.equal(transition(skipped, 2e9, "skip"), skipped);
  assert.deepEqual(transition({ ...done, count: 4, phase: "long" }, 2e9, "skip"), initial());
});

test("durations are integer minutes and cannot change while running or paused", () => {
  const state = initial();
  for (const focus of [0, -1, 1.5, 121, "5", NaN]) {
    const minutes = { ...state.minutes, focus };
    assert.equal(transition(state, 1, "minutes", minutes), state);
    assert.deepEqual(restore({ ...state, minutes }), initial());
  }
  const custom = transition(state, 1, "minutes", { focus: 120, short: 1, long: 8 });
  assert.equal(formatTime(duration(custom)), "120:00");
  const running = transition(custom, 1, "start");
  for (const active of [running, transition(running, 2, "pause")]) {
    assert.equal(transition(active, 3, "minutes", state.minutes), active);
  }
  assert.equal(duration(transition(running, running.deadline)), 60_000);
  assert.deepEqual(restore(null), initial());
  assert.deepEqual(restore({ ...custom, deadline: -1 }), initial());
});
