// Correctness / race-condition test — two scenarios:
//
//   race_reserve: 10 VUs simultaneously POST /reserve for the SAME seat.
//     Redis SET NX is atomic → exactly 1 wins (200), 9 lose (409).
//     Threshold: race_reserve_win count <= 1 (double-reserve must be impossible).
//
//   race_confirm: 10 VUs simultaneously POST /confirm for the SAME seat with NO
//     prior reservation. All skip the Redis ownership check (key missing) and hit
//     the Postgres SELECT FOR UPDATE wall. Exactly 1 wins (200), 9 get 409.
//     Threshold: race_confirm_win count <= 1 (double-booking must be impossible).
//
// IMPORTANT: requires a clean DB. Reset before each run:
//   docker compose down -v && docker compose up -d
//   (wait ~5s for postgres to init the seed data)
//
//   k6 run k6/race.js

import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';
import { BASE_URL, TRIP_ID, SEAT_IDS, JSON_HEADERS, uuidv4 } from './helpers.js';

const reserveWin  = new Counter('race_reserve_win');
const reserveLoss = new Counter('race_reserve_loss');
const confirmWin  = new Counter('race_confirm_win');
const confirmLoss = new Counter('race_confirm_loss');

// Use distinct seats so the two scenarios don't interfere with each other
const SEAT_RESERVE = SEAT_IDS[0]; // seat 1 — contested by race_reserve
const SEAT_CONFIRM = SEAT_IDS[1]; // seat 2 — contested by race_confirm (no reservation)

export const options = {
    scenarios: {
        race_reserve: {
            executor:    'shared-iterations',
            vus:         10,
            iterations:  10,   // each VU fires once, all start immediately
            maxDuration: '15s',
            exec:        'raceReserve',
        },
        race_confirm: {
            executor:    'shared-iterations',
            vus:         10,
            iterations:  10,
            maxDuration: '15s',
            exec:        'raceConfirm',
            startTime:   '20s', // run after reserve race completes
        },
    },
    thresholds: {
        // Core correctness assertion: at most 1 winner each — proves no double-booking
        'race_reserve_win': ['count<=1'],
        'race_confirm_win': ['count<=1'],
        // All responses must be 200 or 409 — no unexpected errors
        http_req_failed: ['rate==0'],
    },
};

// 10 VUs race to reserve the same seat via Redis SET NX
export function raceReserve() {
    const userID = uuidv4();
    const res = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${SEAT_RESERVE}/reserve`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    check(res, { 'reserve is 200 or 409': (r) => r.status === 200 || r.status === 409 });

    if (res.status === 200) reserveWin.add(1);
    if (res.status === 409) reserveLoss.add(1);
}

// 10 VUs race to confirm the same seat bypassing Redis (no reservation key exists).
// Each proceeds directly to SELECT FOR UPDATE — the DB is the only gate.
export function raceConfirm() {
    const userID = uuidv4();
    const res = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${SEAT_CONFIRM}/confirm`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    // 403 is also acceptable if Redis happened to have a stale key from a prior run
    check(res, { 'confirm is 200, 403, or 409': (r) => [200, 403, 409].includes(r.status) });

    if (res.status === 200) confirmWin.add(1);
    if (res.status === 409 || res.status === 403) confirmLoss.add(1);
}
