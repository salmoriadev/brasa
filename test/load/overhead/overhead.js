// Loads one service without a pause and collects its profiles in some of the
// slots of time, the way the collector does. See ../README.md.
import http from 'k6/http';
import exec from 'k6/execution';
import { sleep } from 'k6';

// A pair is two slots: one with collection and one without. Each slot is
//   settle (1 s) | measured (5.5 s, with the 5 s CPU profile and the heap) | rest (1.5 s)
const SLOT = 8000;
const SETTLE = 1000;
const MEASURED = 5500;

const pairs = Number(__ENV.PAIRS);
const requests = open(__ENV.REQUESTS)
  .split('\n')
  .filter((line) => line.trim() !== '')
  .map((line) => {
    const [method, path, ...body] = line.trim().split(' ');
    return { method, path, body: body.join(' ') };
  });

export const options = {
  discardResponseBodies: true,
  scenarios: {
    // The rate does not depend on the answers: a slow service gets a queue, and
    // not less load.
    load: {
      executor: 'constant-arrival-rate',
      exec: 'load',
      rate: Number(__ENV.RATE),
      timeUnit: '1s',
      duration: `${(pairs * 2 * SLOT) / 1000}s`,
      preAllocatedVUs: 50,
      maxVUs: 200,
    },
    collect: {
      executor: 'per-vu-iterations',
      exec: 'collect',
      vus: 1,
      iterations: 1,
      maxDuration: `${(pairs * 2 * SLOT) / 1000 + 30}s`,
    },
  },
};

// The order changes in every pair, so that a slow drift of the machine does not
// favor one of the sides.
function withCollection(slot) {
  const pair = Math.floor(slot / 2);
  return slot % 2 === (pair % 2 === 0 ? 1 : 0);
}

export function load() {
  const elapsed = Date.now() - exec.scenario.startTime;
  const slot = Math.floor(elapsed / SLOT);
  const at = elapsed % SLOT;
  const tags = { name: 'load' };
  if (slot < pairs * 2 && at >= SETTLE && at < SETTLE + MEASURED) {
    tags.pair = String(Math.floor(slot / 2));
    tags.side = withCollection(slot) ? 'with' : 'without';
  }
  const r = requests[exec.scenario.iterationInTest % requests.length];
  http.request(r.method, `${__ENV.TARGET}${r.path}`, r.body || null, { tags });
}

export function collect() {
  const start = exec.scenario.startTime;
  for (let slot = 0; slot < pairs * 2; slot++) {
    if (!withCollection(slot)) continue;
    sleep(Math.max(start + slot * SLOT + SETTLE - Date.now(), 0) / 1000);
    const tags = { name: 'collect' };
    http.get(`${__ENV.DEBUG}/debug/pprof/profile?seconds=5`, { tags });
    http.get(`${__ENV.DEBUG}/debug/pprof/heap`, { tags });
  }
}
