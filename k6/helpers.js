export const BASE_URL = __ENV.BASE_URL || 'http://localhost:8080';
export const TRIP_ID  = __ENV.TRIP_ID  || '00000000-0000-0000-0000-000000000001';

export const SEAT_IDS = [
    '00000000-0000-0000-0001-000000000001',
    '00000000-0000-0000-0001-000000000002',
    '00000000-0000-0000-0001-000000000003',
    '00000000-0000-0000-0001-000000000004',
    '00000000-0000-0000-0001-000000000005',
    '00000000-0000-0000-0001-000000000006',
    '00000000-0000-0000-0001-000000000007',
    '00000000-0000-0000-0001-000000000008',
    '00000000-0000-0000-0001-000000000009',
    '00000000-0000-0000-0001-000000000010',
];

export const JSON_HEADERS = { 'Content-Type': 'application/json' };

export function uuidv4() {
    return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
        const r = (Math.random() * 16) | 0;
        const v = c === 'x' ? r : (r & 0x3) | 0x8;
        return v.toString(16);
    });
}
