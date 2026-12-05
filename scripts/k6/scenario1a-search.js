import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';

const VUS = parseInt(__ENV.VUS || '20', 10);
const DURATION = __ENV.DURATION || '3m';
const TARGET_URL = __ENV.TARGET_URL || 'http://eval-search-harness:18095/eval/search';
const stage3 = __ENV.PROTOCOL === 'stage3';
const queryIDs = stage3 ? JSON.parse(open(__ENV.QUERY_MANIFEST)).queries.map((q) => q.id) : [];
const querySamples = new Counter('stage3_query_samples');

const stage3Thresholds = stage3 ? {
  checks: ['rate==1'],
  http_reqs: [`count>=${Number(__ENV.MIN_SAMPLES || queryIDs.length)}`],
  ...Object.fromEntries(queryIDs.map((id) => [`stage3_query_samples{query_id:${id}}`, ['count>0']])),
} : {};

export const options = {
  vus: VUS,
  duration: DURATION,
  thresholds: { http_req_failed: ['rate==0'], ...stage3Thresholds },
};

const queries = [
  { query: 'printer.cfg', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'quad gantry leveling', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'bed mesh calibration', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'thermistor PID tuning', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'stepper driver TMC2209', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
];

const params = { headers: { 'Content-Type': 'application/json' } };

export default function () {
  if (!stage3) {
    const payload = JSON.stringify(queries[(__ITER + __VU) % queries.length]);
    const res = http.post(TARGET_URL, payload, params);
    check(res, {
      'status is 200': (r) => r.status === 200,
      'has hits': (r) => r.json('count') > 0,
    });
    return;
  }
  const queryID = queryIDs[(__ITER + __VU - 1) % queryIDs.length];
  const scope = __ENV.SCOPE;
  const k = Number(__ENV.K || 10);
  const mode = __ENV.MODE || 'hybrid';
  const res = http.post(TARGET_URL, JSON.stringify({ queryID, scope, k, mode }), params);
  let data = {};
  if (res.status === 200) {
    try { data = res.json() || {}; } catch (_) { data = {}; }
  }
  check(res, {
    'status is 200': (r) => r.status === 200,
    'matches frozen query and build': () =>
      data.queryID === queryID && data.scope === scope && data.k === k && data.mode === mode &&
      data.buildID === __ENV.BUILD_ID && data.runID === __ENV.RUN_ID,
    'has full unique results': () => Array.isArray(data.ids) && data.count === k &&
      data.ids.length === k && new Set(data.ids).size === k,
  });
  querySamples.add(1, { query_id: queryID });
}
