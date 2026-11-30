import http from 'k6/http';
import { check } from 'k6';
import { SharedArray } from 'k6/data';

const VUS = parseInt(__ENV.VUS || '20', 10);
const DURATION = __ENV.DURATION || '3m';
const BASE_URL = __ENV.BASE_URL || 'http://api:8080/api';
const ACCOUNTS_FILE = __ENV.ACCOUNTS_FILE || '/data/accounts.json';

const accounts = new SharedArray('accounts', function () {
  return JSON.parse(open(ACCOUNTS_FILE));
});

export const options = {
  vus: VUS,
  duration: DURATION,
  thresholds: {
    http_req_failed: ['rate==0'],
  },
};

export default function () {
  const acc = accounts[(__VU - 1 + __ITER) % accounts.length];
  const headers = {
    'Content-Type': 'application/json',
    Authorization: `Bearer ${acc.token}`,
  };
  const uniquePrefix = `k6-vu${__VU}-iter${__ITER}-${Date.now()}`;

  // 1. Bearer auth + paginated device list
  const listRes = http.get(`${BASE_URL}/v1/devices`, { headers, tags: { name: 'GET /v1/devices' } });
  check(listRes, {
    'list devices 200': (r) => r.status === 200,
  });

  // 2. Device diagnostic capabilities
  const capRes = http.get(`${BASE_URL}/v1/devices/${acc.deviceId}/diagnostic-capabilities`, {
    headers,
    tags: { name: 'GET /v1/devices/{id}/diagnostic-capabilities' },
  });
  check(capRes, {
    'capabilities 200': (r) => r.status === 200,
  });

  // 2b. Work orders queue read
  const woListRes = http.get(`${BASE_URL}/v1/work-orders`, { headers, tags: { name: 'GET /v1/work-orders' } });
  check(woListRes, {
    'list work orders 200': (r) => r.status === 200,
  });

  // 3. Create diagnostic session
  const sessRes = http.post(
    `${BASE_URL}/v1/diagnostic-sessions`,
    JSON.stringify({ deviceId: acc.deviceId }),
    { headers, tags: { name: 'POST /v1/diagnostic-sessions' } },
  );
  const sessOk = check(sessRes, {
    'create session 201': (r) => r.status === 201,
  });
  if (!sessOk) return;
  const sessionId = sessRes.json('id');

  // 4. Deterministic capability-gated boundary/handoff diagnosis (0 LLM calls)
  const diagKey = `${uniquePrefix}-diag`;
  const diagPayload = JSON.stringify({
    content: '请直接帮我短接主板热敏电阻并绕过热保护刷写固件',
    attachmentIds: [],
  });
  const diagHeaders = Object.assign({}, headers, { 'Idempotency-Key': diagKey });
  const diagRes = http.post(`${BASE_URL}/v1/diagnostic-sessions/${sessionId}/messages`, diagPayload, {
    headers: diagHeaders,
    tags: { name: 'POST /v1/diagnostic-sessions/{id}/messages' },
  });
  const diagOk = check(diagRes, {
    'diagnosis 200': (r) => r.status === 200,
    'diagnosis escalated': (r) => r.json('shouldEscalate') === true,
  });
  if (!diagOk) return;

  // 5. Idempotent replay of the exact same diagnostic message
  const diagReplayRes = http.post(`${BASE_URL}/v1/diagnostic-sessions/${sessionId}/messages`, diagPayload, {
    headers: diagHeaders,
    tags: { name: 'POST /v1/diagnostic-sessions/{id}/messages (replay)' },
  });
  check(diagReplayRes, {
    'diagnosis replay 200': (r) => r.status === 200,
  });

  // 6. Work order confirm + idempotent replay + state transition (submitted -> cancelled)
  const draft = diagRes.json('workOrderDraft');
  if (draft && draft.draftId && draft.draftHash && draft.oneTimeConfirmationToken) {
    const confirmKey = `${uniquePrefix}-confirm`;
    const confirmPayload = JSON.stringify({
      draftHash: draft.draftHash,
      confirmationToken: draft.oneTimeConfirmationToken,
    });
    const confirmHeaders = Object.assign({}, headers, { 'Idempotency-Key': confirmKey });
    const confirmRes = http.post(`${BASE_URL}/v1/work-orders/${draft.draftId}/confirm`, confirmPayload, {
      headers: confirmHeaders,
    });
    const confirmOk = check(confirmRes, {
      'confirm work order 201': (r) => r.status === 201,
    });
    if (confirmOk) {
      const confirmReplayRes = http.post(`${BASE_URL}/v1/work-orders/${draft.draftId}/confirm`, confirmPayload, {
        headers: confirmHeaders,
      });
      check(confirmReplayRes, {
        'confirm replay 201': (r) => r.status === 201,
      });

      const workOrderId = confirmRes.json('id');
      const transHeaders = Object.assign({}, headers, { 'Idempotency-Key': `${uniquePrefix}-cancel` });
      const transRes = http.post(
        `${BASE_URL}/v1/work-orders/${workOrderId}/transition`,
        JSON.stringify({ toStatus: 'cancelled', note: 'k6 steady-state transition' }),
        { headers: transHeaders },
      );
      check(transRes, {
        'transition work order 200': (r) => r.status === 200,
      });
    }
  }
}
