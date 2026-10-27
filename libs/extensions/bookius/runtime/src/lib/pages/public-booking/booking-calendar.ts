import { PublicSlot } from '../../services/public-booking.service';
export type BookingView = 'month' | 'days' | 'week';
export interface BookingDay {
  key: string;
  slots: PublicSlot[];
}
export function dateKey(value: string, timezone: string): string {
  const parts = new Intl.DateTimeFormat('en', {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  }).formatToParts(new Date(value));
  const part = (type: string) => parts.find((p) => p.type === type)?.value;
  return `${part('year')}-${part('month')}-${part('day')}`;
}
export function addDays(key: string, days: number): string {
  const date = new Date(`${key}T12:00:00Z`);
  date.setUTCDate(date.getUTCDate() + days);
  return date.toISOString().slice(0, 10);
}
export function groupSlots(
  slots: PublicSlot[],
  timezone: string,
): BookingDay[] {
  const groups = new Map<string, PublicSlot[]>();
  for (const slot of [...slots].sort(
    (a, b) => Date.parse(a.start) - Date.parse(b.start),
  )) {
    const key = dateKey(slot.start, timezone);
    const day = groups.get(key) ?? [];
    day.push(slot);
    groups.set(key, day);
  }
  return [...groups].map(([key, slots]) => ({ key, slots }));
}
export function monthDays(month: string): string[] {
  const first = `${month}-01`;
  const weekday = (new Date(`${first}T12:00:00Z`).getUTCDay() + 6) % 7;
  return Array.from({ length: 42 }, (_, index) =>
    addDays(first, index - weekday),
  );
}
export function weekDays(key: string): string[] {
  const weekday = (new Date(`${key}T12:00:00Z`).getUTCDay() + 6) % 7;
  return Array.from({ length: 7 }, (_, index) => addDays(key, index - weekday));
}
export function localMinutes(value: string, timezone: string): number {
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone: timezone,
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(new Date(value));
  return (
    Number(parts.find((p) => p.type === 'hour')?.value) * 60 +
    Number(parts.find((p) => p.type === 'minute')?.value)
  );
}
