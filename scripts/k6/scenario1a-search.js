import http from 'k6/http';
import { check } from 'k6';

const VUS = parseInt(__ENV.VUS || '20', 10);
const DURATION = __ENV.DURATION || '3m';
const TARGET_URL = __ENV.TARGET_URL || 'http://eval-search-harness:18095/eval/search';

export const options = {
  vus: VUS,
  duration: DURATION,
  thresholds: {
    http_req_failed: ['rate==0'],
  },
};

const queries = [
  { query: 'printer.cfg', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'quad gantry leveling', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'bed mesh calibration', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'thermistor PID tuning', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
  { query: 'stepper driver TMC2209', brand: 'Voron', model: 'V2.4', firmware_family: 'klipper', limit: 10 },
];

export default function () {
  const payload = JSON.stringify(queries[(__ITER + __VU) % queries.length]);
  const res = http.post(TARGET_URL, payload, {
    headers: { 'Content-Type': 'application/json' },
  });
  check(res, {
    'status is 200': (r) => r.status === 200,
    'has hits': (r) => r.json('count') > 0,
  });
}
