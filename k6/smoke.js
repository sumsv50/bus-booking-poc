// Smoke test — 1 VU, 1 iteration, full happy path.
// Run first to verify the stack is healthy before load testing.
//
//   k6 run k6/smoke.js

import http from 'k6/http';
import { check, fail, sleep } from 'k6';
import { BASE_URL, TRIP_ID, JSON_HEADERS, uuidv4 } from './helpers.js';

export const options = {
    vus: 1,
    iterations: 1,
};

export default function () {
    const userID = uuidv4();

    // 1. GET seat map
    const seatsRes = http.get(`${BASE_URL}/trips/${TRIP_ID}/seats`);
    check(seatsRes, {
        'GET /seats → 200':        (r) => r.status === 200,
        'body is a JSON array':    (r) => Array.isArray(JSON.parse(r.body)),
        'at least one seat exists':(r) => JSON.parse(r.body).length > 0,
    });

    const seats = JSON.parse(seatsRes.body);
    const available = seats.filter((s) => s.status === 'available');
    if (available.length === 0) {
        fail('no available seats — reset DB with: docker compose down -v && docker compose up -d');
    }
    const seat = available[0];

    // 2. Soft reserve
    const reserveRes = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${seat.id}/reserve`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    check(reserveRes, {
        'POST /reserve → 200':           (r) => r.status === 200,
        'reserve returns status=reserved':(r) => JSON.parse(r.body).status === 'reserved',
    });

    // 3. Hard confirm (mock payment always succeeds)
    const confirmRes = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${seat.id}/confirm`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    check(confirmRes, {
        'POST /confirm → 200':             (r) => r.status === 200,
        'confirm returns status=confirmed': (r) => JSON.parse(r.body).status === 'confirmed',
    });

    // Wait for the 3s seat map cache to expire, then verify the seat shows as sold.
    sleep(3);
    const afterRes = http.get(`${BASE_URL}/trips/${TRIP_ID}/seats`);
    const afterSeat = JSON.parse(afterRes.body).find((s) => s.id === seat.id);
    check(afterSeat, {
        'seat status is sold after cache expiry': (s) => s && s.status === 'sold',
    });
}
