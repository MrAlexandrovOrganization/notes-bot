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
    assert.equal(transition(state, 1, "configure", { cycle: 4, minutes }), state);
    assert.deepEqual(restore({ ...state, minutes }), initial());
  }
  const custom = transition(state, 1, "configure", { cycle: 4, minutes: { focus: 120, short: 1, long: 8 } });
  assert.equal(formatTime(duration(custom)), "120:00");
  const running = transition(custom, 1, "start");
  for (const active of [running, transition(running, 2, "pause")]) {
    assert.equal(transition(active, 3, "configure", { cycle: 2, minutes: state.minutes }), active);
  }
  assert.equal(duration(transition(running, running.deadline)), 60_000);
  assert.deepEqual(restore(null), initial());
  assert.deepEqual(restore({ ...custom, deadline: -1 }), initial());
});

test("old snapshots retain deadlines, pauses, settings and progress in four-interval cycles", () => {
  const running = transition({ ...initial(), count: 2, notifications: true }, 12, "start");
  const paused = transition(running, 12_000, "pause");
  const rest = { ...initial(), count: 4, phase: "long", paused: 15_000 };
  for (const snapshot of [running, paused, rest]) {
    const { cycle, ...old } = snapshot;
    assert.equal(cycle, 4);
    assert.deepEqual(restore(old), snapshot);
  }
});

test("cycle boundaries, restoration and reset after taking or skipping the long break", () => {
  for (const cycle of [1, 3, 12]) {
    let state = transition(initial(), 0, "configure", { cycle, minutes: initial().minutes });
    const ready = state;
    let now = 100;
    for (let count = 1; count <= cycle; count++) {
      state = transition(state, now, "start");
      now = state.deadline;
      state = transition(restore(state), now);
      assert.equal(state.count, count);
      assert.equal(state.phase, count === cycle ? "long" : "short");
      assert.deepEqual(restore(state), state);
      const skipped = transition(state, now, "skip");
      state = transition(state, now, "start");
      now = state.deadline;
      state = transition(state, now);
      assert.deepEqual({ ...state, notice: false }, skipped);
    }
    assert.deepEqual({ ...state, notice: false }, ready);
  }
});

test("changing cycle size preserves credit and recalculates the next break before starting", () => {
  const minutes = initial().minutes;
  const ready = { ...initial(), count: 3 };
  const reached = transition(ready, 0, "configure", { cycle: 3, minutes });
  assert.equal(reached.phase, "long");
  assert.equal(reached.count, 3);
  const extended = transition(reached, 0, "configure", { cycle: 6, minutes });
  assert.equal(extended.phase, "short");
  assert.equal(extended.count, 3);
  const shortened = transition(extended, 10, "configure", { cycle: 2, minutes, start: true });
  assert.equal(shortened.phase, "long");
  assert.equal(shortened.count, 2);
  assert.equal(shortened.deadline, 10 + 15 * 60_000);
  assert.deepEqual(restore(shortened), shortened);
});

test("rejects invalid cycle settings and inconsistent snapshots", () => {
  const state = { ...initial(), count: 1 };
  for (const cycle of [0, -1, 1.5, 13, "4", null, NaN]) {
    assert.equal(transition(state, 1, "configure", { cycle, minutes: state.minutes, start: true }), state);
    assert.deepEqual(restore({ ...state, cycle }), initial());
  }
  assert.deepEqual(restore({ ...state, cycle: 1 }), initial());
  assert.deepEqual(restore({ ...state, cycle: 5, phase: "long" }), initial());
});
