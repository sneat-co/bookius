import { describe, expect, it } from 'vitest';
import {
  addDays,
  dateKey,
  groupSlots,
  monthDays,
  weekDays,
  localMinutes,
} from './booking-calendar';
describe('booking calendar dates', () => {
  it('groups by explicit timezone across midnight and daylight saving changes', () => {
    const slots = [
      { start: '2026-10-25T01:30:00Z', end: '2026-10-25T01:50:00Z' },
      { start: '2026-10-24T23:30:00Z', end: '2026-10-24T23:50:00Z' },
    ];
    expect(
      groupSlots(slots, 'Europe/Dublin').map((day) => [
        day.key,
        day.slots.length,
      ]),
    ).toEqual([['2026-10-25', 2]]);
    expect(groupSlots(slots, 'America/New_York').map((day) => day.key)).toEqual(
      ['2026-10-24'],
    );
    expect(dateKey(slots[0].start, 'Pacific/Auckland')).toBe('2026-10-25');
    expect(localMinutes(slots[0].start, 'Europe/Dublin')).toBe(90);
  });
  it('makes Monday-first month and week grids across year and leap boundaries', () => {
    expect(monthDays('2027-01')).toHaveLength(42);
    expect(monthDays('2027-01')[0]).toBe('2026-12-28');
    expect(weekDays('2027-01-01')).toEqual([
      '2026-12-28',
      '2026-12-29',
      '2026-12-30',
      '2026-12-31',
      '2027-01-01',
      '2027-01-02',
      '2027-01-03',
    ]);
    expect(addDays('2028-02-28', 1)).toBe('2028-02-29');
  });
});
