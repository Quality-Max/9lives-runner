import {test, expect} from '@playwright/test';
import {TargetApp, targetCapabilities, type TargetDriver, type TargetContext} from '@9l/playwright';
import {setTimeout as delay} from 'node:timers/promises';

function appWithText(read: (context: TargetContext) => Promise<string>, lifetime = 2000) {
  const driver: TargetDriver = {
    kind: 'android-fake', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => {},
    observeTestId: async () => [{
      tap: async () => {}, fill: async () => {}, visible: async () => true,
      state: async () => true, text: read,
    }],
  };
  return new TargetApp(driver, driver, {deadlineMs: Date.now() + lifetime});
}
const blocked = async (context: TargetContext): Promise<string> => {
  await delay(1000, undefined, {signal: context.signal});
  return 'late';
};

for (const requested of [undefined, 300000, 420000, 600000]) {
  test(`iOS open observes timeout ${requested ?? 'default'}`, async () => {
    const started = Date.now();
    let observed = 0;
    const driver: TargetDriver = {
      kind: 'ios', appId: 'startup', version: '9l.target/7', capabilities: targetCapabilities,
      open: async context => { observed = context.deadlineMs; throw new Error('probe'); },
      reset: async () => {}, close: async () => {}, observeTestId: async () => [],
    };
    const app = new TargetApp(driver, driver, {deadlineMs: started + 700000});
    try {
      await expect(app.open({timeoutMs: requested})).rejects.toThrow('operation_failed');
      const expected = requested ?? 300000;
      expect(observed - started).toBeGreaterThanOrEqual(expected);
      expect(observed).toBeLessThanOrEqual(Date.now() + expected);
    } finally { await app.close(); }
  });
}

test('iOS startup remains capped by the attempt deadline', async () => {
  const deadlineMs = Date.now() + 2000;
  let observed = 0;
  const driver: TargetDriver = {
    kind: 'ios', appId: 'startup', version: '9l.target/7', capabilities: targetCapabilities,
    open: async context => { observed = context.deadlineMs; throw new Error('probe'); },
    reset: async () => {}, close: async () => {}, observeTestId: async () => [],
  };
  const app = new TargetApp(driver, driver, {deadlineMs});
  try {
    await expect(app.open({timeoutMs: 600000})).rejects.toThrow('operation_failed');
    expect(observed).toBe(deadlineMs);
  } finally { await app.close(); }
});

for (const [kind, operation, timeoutMs] of [
  ['ios', 'open', 600001], ['ios', 'reset', 180001], ['android', 'open', 180001],
] as const) {
  test(`${kind} ${operation} rejects timeout ${timeoutMs} before dispatch`, async () => {
    let dispatches = 0;
    const driver: TargetDriver = {
      kind, appId: 'startup', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => { dispatches++; }, reset: async () => { dispatches++; },
      close: async () => {}, observeTestId: async () => [],
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 400000});
    try {
      await expect(app[operation]({timeoutMs})).rejects.toThrow('invalid_timeout');
      expect(dispatches).toBe(0);
    } finally { await app.close(); }
  });
}

for (const kind of ['ios', 'android'] as const) for (const reason of ['operation_timeout', 'deadline']) {
  test(`${kind} open keeps the active phase when ${reason} beats the driver's rejection`, async () => {
    let closed = 0;
    const setup = {stage: 'open', classification: 'unknown', reason: 'device-state-unknown', phase: kind === 'ios' ? 'bootstatus' : 'gateway'} as const;
    const driver: TargetDriver = {
      kind, appId: 'startup', version: '9l.target/7', capabilities: targetCapabilities,
      open: async context => { await blocked(context); },
      setup: () => closed ? undefined : setup,
      reset: async () => {}, close: async () => { closed++; }, observeTestId: async () => [],
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + (reason === 'deadline' ? 100 : 3000)});
    try {
      await expect(app.open({timeoutMs: reason === 'deadline' ? 1000 : 100})).rejects.toThrow(reason);
      const records = test.info().attachments.filter(a => a.name === '9l.target-setup');
      expect(records).toHaveLength(1);
      expect(JSON.parse(records[0].body!.toString())).toEqual(setup);
    } finally { await app.close(); }
    expect(closed).toBe(1);
  });
}

test('Android open preserves the original failure and accepts only a closed phase', async () => {
  const phase = {stage: 'open', classification: 'unknown', reason: 'device-state-unknown', phase: 'instrumentation'} as const;
  for (const record of [phase, {...phase, phase: 'arbitrary text'}, {...phase, extra: true}]) {
    const driver: TargetDriver = {
      kind: 'android', appId: 'startup', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => { throw new Error('local transport failure'); },
      setup: () => record as typeof phase,
      reset: async () => {}, close: async () => {}, observeTestId: async () => [],
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 3000});
    try {
      await expect(app.open()).rejects.toThrow('operation_failed');
    } finally { await app.close(); }
  }
  const records = test.info().attachments.filter(a => a.name === '9l.target-setup');
  expect(records.map(a => JSON.parse(a.body!.toString()))).toEqual([phase]);
});

test('a completed false observation rejects the assertion at its polling bound', async () => {
  let reads = 0;
  const app = appWithText(context => ++reads === 1 ? Promise.resolve('wrong') : blocked(context));
  try {
    await expect(app.getByTestId('receipt').toHaveText('wanted', 100)).rejects.toThrow('assertion_failed');
    expect(reads).toBeGreaterThan(1);
  } finally { await app.close(); }
});

test('a single text comparison preserves the first mismatch while the default waits for a match', async () => {
  let reads = 0;
  const read = async () => ++reads === 1 ? 'wrong' : 'wanted';
  const once = appWithText(read);
  try {
    await expect(once.getByTestId('receipt').toHaveText('wanted', 400, {poll: false})).rejects.toThrow('assertion_failed');
    expect(reads).toBe(1);
  } finally { await once.close(); }
  reads = 0;
  const polling = appWithText(read);
  try {
    await polling.getByTestId('receipt').toHaveText('wanted', 400);
    expect(reads).toBe(2);
  } finally { await polling.close(); }
});

test('a single text read that never completes cannot establish a mismatch', async () => {
  const app = appWithText(blocked);
  try { await expect(app.getByTestId('receipt').toHaveText('wanted', 100, {poll: false})).rejects.toThrow('operation_timeout'); }
  finally { await app.close(); }
});

test('a stalled read after a mismatch keeps the native assertion probe before close', async () => {
  const events: string[] = [];
  let reads = 0;
  const driver: TargetDriver = {
    kind: 'ios', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => { events.push('close'); },
    observeTestId: async () => [{
      tap: async () => {}, fill: async () => {}, visible: async () => true, state: async () => true,
      text: async c => ++reads === 1 ? 'wrong' : blocked(c),
    }],
    probe: async failure => {
      events.push(failure.reason);
      return {server: 'unread', agent: 'unread', command: 'failed', lookupBefore: 'ok', control: 'unread',
        twin: 'unread', snapshot: 'unread', appTree: 'unread', appProcess: 'running'};
    },
  };
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 3000});
  try {
    await expect(app.getByTestId('receipt').toHaveText('wanted', 400)).rejects.toThrow('assertion_failed');
    expect(reads).toBe(2);
    expect(events).toEqual(['assertion_failed', 'close']);
    const layers = test.info().attachments.filter(a => a.name === '9l.target-layer');
    expect(layers).toHaveLength(1);
    expect(JSON.parse(layers[0].body!.toString())).toMatchObject({
      operation: 'assert-text', reason: 'assertion_failed', layer: 'unknown', agent: 'unread',
    });
  } finally { await app.close(); }
});

// The Android isolation controls (#244) fail on purpose on a settled status
// and then read the app's log from the live device. On a device whose reads
// stall after the first, polling ends with the same reason but a failed
// command and a closed driver; one comparison keeps both.
for (const poll of [true, false]) {
  test(`a known mismatch ${poll ? 'polled into a stalled read closes the device' : 'compared once leaves the device readable'}`, async () => {
    let reads = 0, closed = 0, command: 'none' | 'failed' = 'none', lookupBefore: 'ok' | 'failed' = 'ok';
    const driver: TargetDriver = {
      kind: 'android', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => {}, reset: async () => {}, close: async () => { closed++; },
      observeTestId: async (_id, context) => {
        if (++reads > 1) {
          try { await blocked(context); } catch (error) { command = lookupBefore = 'failed'; throw error; }
        }
        return [{tap: async () => {}, fill: async () => {}, visible: async () => true, state: async () => true, text: async () => 'Signed in'}];
      },
      probe: async () => ({server: 'alive', agent: 'alive', command, lookupBefore, control: 'present',
        twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'unread'}),
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 3000});
    try {
      await expect(app.getByTestId('session.status').toHaveText('Signed out', 400, {poll})).rejects.toThrow('assertion_failed');
      expect(reads).toBe(poll ? 2 : 1);
      expect(closed).toBe(poll ? 1 : 0);
      const layers = test.info().attachments.filter(a => a.name === '9l.target-layer').map(a => JSON.parse(a.body!.toString()));
      expect(layers).toHaveLength(1);
      expect(layers[0]).toMatchObject({operation: 'assert-text', reason: 'assertion_failed', control: 'present',
        ...(poll ? {layer: 'unknown', command: 'failed', lookupBefore: 'failed'} : {layer: 'app', command: 'none', lookupBefore: 'ok'})});
    } finally { await app.close(); }
  });
}

// The assertion's own bound names itself; deadline is reserved for the attempt's.
test('a deadline before any completed observation stays inconclusive', async () => {
  const app = appWithText(blocked);
  try { await expect(app.getByTestId('receipt').toHaveText('wanted', 100)).rejects.toThrow('operation_timeout'); }
  finally { await app.close(); }
});

test('a failed read allows recovery but cannot hide a stalled retry', async () => {
  for (const stall of [false, true]) {
    let reads = 0;
    const app = appWithText(async context => {
      if (++reads === 1) throw new Error('synthetic unavailable read');
      return stall ? blocked(context) : 'wanted';
    }, 60_000);
    try {
      const result = app.getByTestId('receipt').toHaveText('wanted', 500);
      if (stall) await expect(result).rejects.toThrow('operation_timeout');
      else await result;
      expect(reads).toBe(2);
    } finally { await app.close(); }
  }
});

test('cancellation after a false observation keeps cancellation', async () => {
  let reads = 0;
  const app = appWithText(async context => {
    if (++reads === 1) return 'wrong';
    app.cancel();
    return blocked(context);
  });
  try { await expect(app.getByTestId('receipt').toHaveText('wanted', 100)).rejects.toThrow('canceled'); }
  finally { await app.close(); }
});

test('the outer deadline after a false observation keeps the outer deadline', async () => {
  let reads = 0;
  const app = appWithText(context => ++reads === 1 ? Promise.resolve('wrong') : blocked(context), 100);
  try { await expect(app.getByTestId('receipt').toHaveText('wanted', 1000)).rejects.toThrow('deadline'); }
  finally { await app.close(); }
});

// Read times vary: one slow read early (300 ms), fast ones after, and a slower
// one (400 ms) once 600 ms have passed. The first read leaves room to poll on,
// so only a budget that remembers the slowest read stops before that late
// read; one on the last read alone, with or without margin, starts it near
// the end, overruns the bound and releases the Android driver.
test('a failing assertion with uneven read times ends before its bound and keeps the Android driver', async () => {
  let closed = 0, reads = 0;
  const started = Date.now();
  const read = async (context: TargetContext) => {
    reads++;
    await delay(reads === 1 ? 300 : Date.now() - started >= 600 ? 400 : 50, undefined, {signal: context.signal});
    return 'wrong';
  };
  const driver: TargetDriver = {
    kind: 'android', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => { closed++; },
    observeTestId: async () => [{tap: async () => {}, fill: async () => {}, visible: async () => true, state: async () => true, text: read}],
  };
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
  try {
    await expect(app.getByTestId('receipt').toHaveText('wanted', 1000)).rejects.toThrow('assertion_failed');
    expect(Date.now() - started).toBeLessThan(1000);
    expect(reads).toBeGreaterThan(1);
    expect(closed).toBe(0);
  } finally { await app.close(); }
});

test('an Android operation deadline closes the driver even when abort settles its transport', async () => {
  let closed = 0;
  const driver: TargetDriver = {
    kind: 'android', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => { closed++; },
    observeTestId: async () => [{
      tap: context => new Promise((_, reject) => {
        context.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
      }),
      fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
    }],
  };
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 2000});
  try {
    await expect(app.getByTestId('send').tap({timeoutMs: 50})).rejects.toThrow('operation_timeout');
    expect(closed).toBe(1);
  } finally { await app.close(); }
});

// An app that stopped running ends an operation as a timeout, and only a
// live driver can say so: the layer probe is asked before the driver closes.
for (const kind of ['android', 'ios'] as const) {
  test(`an ${kind} operation that runs out of its own time is probed, then its driver is closed`, async () => {
    const events: string[] = [];
    const driver: TargetDriver = {
      kind, appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => {}, reset: async () => {}, close: async () => { events.push('close'); },
      observeTestId: async () => [{
        tap: context => new Promise((_, reject) => {
          context.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
        }),
        fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
      }],
      probe: async failure => {
        events.push(`probe ${failure.operation} ${failure.reason} ${failure.control}`);
        return {server: 'alive', agent: 'unreachable', command: 'failed', lookupBefore: 'ok',
          control: 'unread', twin: 'unread', snapshot: 'unread', appTree: 'unread', appProcess: 'stopped'};
      },
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 5000});
    try {
      await expect(app.getByTestId('send').tap({timeoutMs: 50})).rejects.toThrow('operation_timeout');
      expect(events).toEqual(['probe tap operation_timeout send', 'close']);
      const layers = test.info().attachments.filter(a => a.name === '9l.target-layer');
      expect(layers).toHaveLength(1);
      expect(JSON.parse(layers[0].body!.toString())).toMatchObject({
        operation: 'tap', reason: 'operation_timeout', layer: 'app', appProcess: 'stopped', agent: 'unreachable',
      });
      // The session is over: nothing runs after it, and nothing is probed twice.
      await expect(app.getByTestId('send').tap({timeoutMs: 50})).rejects.toThrow('operation_timeout');
      expect(events).toEqual(['probe tap operation_timeout send', 'close']);
    } finally { await app.close(); }
  });
}

for (const late of [false, true]) {
  test(late ? 'a probe that blocks past the attempt deadline cannot attach evidence' :
    'a successful diagnostic read cannot erase the failed command from the layer record', async () => {
    let command: 'none' | 'failed' = 'none';
    const driver: TargetDriver = {
      kind: 'android', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => {}, reset: async () => {}, close: async () => {},
      observeTestId: async () => [{
        tap: async () => { command = 'failed'; throw new Error('tap failed'); },
        fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
      }],
      diagnose: async () => { command = 'none'; return undefined; },
      probe: async (_, context) => {
        // Hold the event loop so the overdue timer loses the promise race.
        if (late) while (Date.now() <= context.deadlineMs) {}
        return {server: 'alive', agent: 'alive', command, lookupBefore: 'ok', control: 'present',
          twin: 'unread', snapshot: 'ok', appTree: 'unread', appProcess: 'unread'};
      },
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + (late ? 200 : 2000)});
    try {
      await expect(app.getByTestId('send').tap({timeoutMs: 1000})).rejects.toThrow('operation_failed');
      const layers = test.info().attachments.filter(a => a.name === '9l.target-layer');
      expect(layers).toHaveLength(late ? 0 : 1);
      if (!late) {
        expect(command).toBe('none');
        expect(JSON.parse(layers[0].body!.toString())).toMatchObject({command: 'failed', layer: 'unknown'});
      }
    } finally { await app.close(); }
  });
}

test('a probe that never answers holds a timed-out operation for its bound only, capped by the attempt', async () => {
  const events: string[] = [];
  const driver: TargetDriver = {
    kind: 'ios', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => { events.push('close'); },
    observeTestId: async () => [{
      tap: context => new Promise((_, reject) => {
        context.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
      }),
      fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
    }],
    probe: () => { events.push('probe'); return new Promise<undefined>(() => {}); },
  };
  const started = Date.now();
  const app = new TargetApp(driver, driver, {deadlineMs: started + 600});
  try {
    await expect(app.getByTestId('send').tap({timeoutMs: 50})).rejects.toThrow('operation_timeout');
    expect(Date.now() - started).toBeLessThan(2000);
    expect(events).toEqual(['probe', 'close']);
  } finally { await app.close(); }
});

test('the attempt deadline closes a native driver unprobed', async () => {
  const events: string[] = [];
  const driver: TargetDriver = {
    kind: 'ios', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => { events.push('close'); },
    observeTestId: async () => [{
      tap: context => new Promise((_, reject) => {
        context.signal.addEventListener('abort', () => reject(new Error('aborted')), {once: true});
      }),
      fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
    }],
    probe: async () => { events.push('probe'); return undefined; },
  };
  const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 100});
  try {
    await expect(app.getByTestId('send').tap({timeoutMs: 2000})).rejects.toThrow('deadline');
    expect(events).toEqual(['close']);
  } finally { await app.close(); }
});

for (const outcome of ['resolve', 'reject']) {
  test(`an Android transport that ${outcome}s past its deadline cannot beat the timer`, async () => {
    let closed = 0;
    const driver: TargetDriver = {
      kind: 'android', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
      open: async () => {}, reset: async () => {}, close: async () => { closed++; },
      observeTestId: async () => [{
        tap: async context => {
          // Hold the event loop so the driver's completion runs before the
          // overdue SDK timer, as a native transport timeout can in practice.
          while (Date.now() <= context.deadlineMs) { /* deliberate timer delay */ }
          if (outcome === 'reject') throw new Error('transport_failed');
        },
        fill: async () => {}, visible: async () => true, state: async () => true, text: async () => '',
      }],
    };
    const app = new TargetApp(driver, driver, {deadlineMs: Date.now() + 2000});
    try {
      await expect(app.getByTestId('send').tap({timeoutMs: 30})).rejects.toThrow('operation_timeout');
      expect(closed).toBe(1);
    } finally { await app.close(); }
  });
}

// Queries answer only when their wait ran to its end, from reads that completed.
function appWithVisibility(read: (context: TargetContext) => Promise<boolean>, lifetime = 2000) {
  const driver: TargetDriver = {
    kind: 'android-fake', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => {},
    observeTestId: async () => [{tap: async () => {}, fill: async () => {}, visible: read, state: async () => true, text: async () => ''}],
  };
  return new TargetApp(driver, driver, {deadlineMs: Date.now() + lifetime});
}

test('a query that Go\'s deadline cut short does not answer false', async () => {
  const app = appWithVisibility(async () => false, 400);
  try { await expect(app.getByTestId('banner').isVisible({timeoutMs: 5000})).rejects.toThrow('9lives target stopped: deadline'); }
  finally { await app.close(); }
});

test('a single query observation answers false even near the deadline', async () => {
  const app = appWithVisibility(async () => false, 400);
  try { expect(await app.getByTestId('banner').isVisible()).toBe(false); }
  finally { await app.close(); }
});

test('a polled query whose own bound ends answers false and keeps the session', async () => {
  const app = appWithVisibility(async () => false);
  try {
    expect(await app.getByTestId('banner').isVisible({timeoutMs: 200})).toBe(false);
    expect(await app.getByTestId('banner').isVisible()).toBe(false);
  } finally { await app.close(); }
});

test('a visibility poll leaves room to return a completed negative read', async () => {
  let reads = 0, shown = false;
  const app = appWithVisibility(async context => {
    reads++;
    // A final transport request with almost no time left would stall.
    if (context.deadlineMs - Date.now() <= 20) await blocked(context);
    return shown;
  });
  try {
    const banner = app.getByTestId('banner');
    expect(await banner.isVisible({timeoutMs: 265})).toBe(false);
    expect(reads).toBeGreaterThan(1);
    shown = true;
    expect(await banner.isVisible()).toBe(true);
  } finally { await app.close(); }
});

test('a stalled visibility read after a negative read still times out', async () => {
  let reads = 0;
  const app = appWithVisibility(async context => {
    if (++reads > 1) await blocked(context);
    return false;
  });
  try {
    await expect(app.getByTestId('banner').isVisible({timeoutMs: 200})).rejects.toThrow('operation_timeout');
    expect(reads).toBe(2);
  } finally { await app.close(); }
});

test('a failed read after a false observation ends the query', async () => {
  let reads = 0;
  const app = appWithVisibility(async () => { if (++reads === 1) return false; throw new Error('transport down'); });
  try { await expect(app.getByTestId('banner').isVisible({timeoutMs: 500})).rejects.toThrow('9lives target stopped: operation_failed'); }
  finally { await app.close(); }
});

test('a null timeout is invalid, not the default', async () => {
  for (const call of [(app: TargetApp) => app.getByTestId('banner').isVisible({timeoutMs: null as unknown as number}),
    (app: TargetApp) => app.reset({timeoutMs: null as unknown as number})]) {
    const app = appWithVisibility(async () => true);
    try { await expect(call(app)).rejects.toThrow('9lives target stopped: invalid_timeout'); }
    finally { await app.close(); }
  }
});

// Actions wait, within their own bound, for their control to appear, then
// act once; only the read-only lookup repeats.
function appWithLateControl(appearAfterMs: number, observations: {count: number}, taps: {count: number}, ambiguous = false, lifetime = 5000) {
  const shownAt = Date.now() + appearAfterMs;
  const handle = {tap: async () => { taps.count++; }, fill: async () => {}, visible: async () => true, state: async () => true, text: async () => ''};
  const driver: TargetDriver = {
    kind: 'android-fake', appId: 'assertion', version: '9l.target/7', capabilities: targetCapabilities,
    open: async () => {}, reset: async () => {}, close: async () => {},
    observeTestId: async () => { observations.count++; return ambiguous ? [handle, handle] : Date.now() >= shownAt ? [handle] : []; },
  };
  return new TargetApp(driver, driver, {deadlineMs: Date.now() + lifetime});
}

test('an action waits for a control that appears late, then acts once', async () => {
  const observations = {count: 0}, taps = {count: 0};
  const app = appWithLateControl(300, observations, taps);
  try {
    await app.getByTestId('next').tap({timeoutMs: 2000});
    expect(taps.count).toBe(1);
    expect(observations.count).toBeGreaterThan(1);
  } finally { await app.close(); }
});

test('a control that never appears is missing before the action bound, not a timeout', async () => {
  const observations = {count: 0}, taps = {count: 0};
  const app = appWithLateControl(60_000, observations, taps);
  try {
    const started = Date.now();
    await expect(app.getByTestId('next').tap({timeoutMs: 600})).rejects.toThrow('9lives target stopped: missing_test_id');
    expect(Date.now() - started).toBeLessThan(1500);
    expect(taps.count).toBe(0);
  } finally { await app.close(); }
});

test('an ambiguous control fails at once without waiting', async () => {
  const observations = {count: 0}, taps = {count: 0};
  const app = appWithLateControl(0, observations, taps, true);
  try {
    await expect(app.getByTestId('next').tap({timeoutMs: 2000})).rejects.toThrow('ambiguous_test_id');
    expect(observations.count).toBe(1);
    expect(taps.count).toBe(0);
  } finally { await app.close(); }
});

test('an action wait cut short by the worker deadline is a deadline, not a missing control', async () => {
  const observations = {count: 0}, taps = {count: 0};
  const app = appWithLateControl(60_000, observations, taps, false, 300);
  try {
    await expect(app.getByTestId('next').tap({timeoutMs: 2000})).rejects.toThrow('9lives target stopped: deadline');
    expect(taps.count).toBe(0);
  } finally { await app.close(); }
});
