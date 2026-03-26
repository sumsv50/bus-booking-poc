// Peak load test — two concurrent scenarios:
//   1. seat_map_flood:  50 VUs hammering GET /seats for 30s
//      → validates Redis 3s cache + singleflight under fan-in pressure
//   2. booking_flow:    ramps to 20 VUs doing full reserve → confirm flows
//      → validates the system under realistic booking traffic
//
// Requires a fresh DB with 10 available seats.
// Reset: docker compose down -v && docker compose up -d
//
//   k6 run k6/load.js

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter, Rate } from 'k6/metrics';
import { BASE_URL, TRIP_ID, JSON_HEADERS, uuidv4 } from './helpers.js';

// Tell k6 that 2xx and 409 are both expected outcomes.
// 409 = intentional race-condition loss (SET NX or SELECT FOR UPDATE).
// Only transport errors and 5xx responses will count as failures.
http.setResponseCallback(http.expectedStatuses({ min: 200, max: 299 }, 409));

const bookingSuccess  = new Counter('booking_success_total');
const bookingConflict = new Counter('booking_conflict_total');
const cacheHitProxy   = new Rate('seat_map_sub20ms'); // fast responses ≈ cache hits

export const options = {
    scenarios: {
        seat_map_flood: {
            executor:  'constant-vus',
            vus:       10000,
            duration:  '30s',
            exec:      'seatMapScenario',
        },
        booking_flow: {
            executor: 'ramping-vus',
            startVUs: 10000,
            stages: [
                { duration: '5s', target: 11000 },
                { duration: '10s', target: 12000 },
                { duration: '15s', target: 0  },
            ],
            exec:      'bookingFlowScenario',
            startTime: '5s', // start after the cache is warm
        },
    },
    thresholds: {
        http_req_failed:       ['rate<0.01'],  // only transport errors and 5xx count as failures
        http_req_duration:     ['p(95)<500'],  // p95 response time < 500ms
        booking_success_total: ['count>0'],    // at least one booking completed
    },
};

// Scenario 1: pure read — validates cache + singleflight under fan-in
export function seatMapScenario() {
    const res = http.get(`${BASE_URL}/trips/${TRIP_ID}/seats`);
    check(res, {
        'seat map 200':    (r) => r.status === 200,
        'body is array':   (r) => Array.isArray(JSON.parse(r.body)),
    });
    cacheHitProxy.add(res.timings.duration < 20);
    sleep(0.1);
}

// Scenario 2: full booking flow — reserve then confirm under concurrency
export function bookingFlowScenario() {
    const userID = uuidv4();

    // GET seat map to find an available seat
    const seatsRes = http.get(`${BASE_URL}/trips/${TRIP_ID}/seats`);
    if (!check(seatsRes, { 'seats fetch 200': (r) => r.status === 200 })) return;

    const available = JSON.parse(seatsRes.body).filter((s) => s.status === 'available');
    if (available.length === 0) return; // all sold — expected as test runs on a small seed set

    // Pick a random available seat to spread contention across all 10 seats
    const seat = available[Math.floor(Math.random() * available.length)];

    // Soft reserve
    const reserveRes = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${seat.id}/reserve`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    if (reserveRes.status === 409) {
        bookingConflict.add(1); // lost the Redis SET NX race — expected under concurrency
        return;
    }
    check(reserveRes, { 'reserve 200': (r) => r.status === 200 });

    // Simulate user reviewing the payment page
    sleep(Math.random() * 0.3 + 0.1);

    // Hard confirm
    const confirmRes = http.post(
        `${BASE_URL}/trips/${TRIP_ID}/seats/${seat.id}/confirm`,
        JSON.stringify({ user_id: userID }),
        { headers: JSON_HEADERS },
    );
    if (confirmRes.status === 409) {
        bookingConflict.add(1); // lost the SELECT FOR UPDATE race
        return;
    }
    if (check(confirmRes, { 'confirm 200': (r) => r.status === 200 })) {
        bookingSuccess.add(1);
    }

    sleep(Math.random() * 0.5);
}
