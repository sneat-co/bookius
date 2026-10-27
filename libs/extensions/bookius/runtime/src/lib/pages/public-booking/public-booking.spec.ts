import '@angular/compiler';
import { Injector, runInInjectionContext } from '@angular/core';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { SneatApiService } from '@sneat/api';
import { of, Subject, throwError } from 'rxjs';
import { beforeEach, describe, it, expect, vi } from 'vitest';
import {
  PublicBooking,
  PublicBookingService,
} from '../../services/public-booking.service';
import { BookiusPublicBookingPageComponent } from './bookius-public-booking-page.component';
const slot = {
  start: '2027-01-12T10:00:00Z',
  end: '2027-01-12T10:20:00Z',
  timezone: 'Europe/Dublin',
};
const page = {
  handle: 'alex',
  displayName: 'Alex',
  durationMinutes: 20,
  durationOptions: [10, 15, 20, 30, 60],
  timezone: 'Europe/Dublin',
  slots: [slot],
};
describe('public booking', () => {
  beforeEach(() => sessionStorage.clear());
  it('reads and books anonymously while owner calls use authentication', () => {
    const api = {
      postAsAnonymous: vi.fn((endpoint: string, body: unknown) => {
        void endpoint;
        void body;
        return of(page);
      }),
      post: vi.fn(() => of({})),
    };
    const injector = Injector.create({
      providers: [{ provide: SneatApiService, useValue: api }],
    });
    const service = runInInjectionContext(
      injector,
      () => new PublicBookingService(),
    );
    service.get('alex');
    service.book({
      handle: 'alex',
      requestedSlot: slot,
      visitorName: 'Guest',
      visitorEmail: 'guest@example.com',
      subject: 'Topic',
      message: '',
    });
    service.bookings('alex');
    expect(api.postAsAnonymous.mock.calls.map((c) => c[0])).toEqual([
      'bookius/public_page_get',
      'bookius/public_booking_create',
    ]);
    expect(api.post).toHaveBeenCalledWith('bookius/owner_bookings_list', {
      handle: 'alex',
    });
  });
  function component(api: object) {
    const injector = Injector.create({
      providers: [
        { provide: PublicBookingService, useValue: api },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              paramMap: convertToParamMap({ handle: 'alex' }),
              queryParamMap: convertToParamMap({
                topic: 'Project demo',
                context: 'Existing project',
              }),
            },
          },
        },
      ],
    });
    return runInInjectionContext(
      injector,
      () => new BookiusPublicBookingPageComponent(),
    );
  }
  it('loads a cold link, carries topic/context and blocks duplicate submit until confirmed', () => {
    const result = new Subject<PublicBooking>();
    const api = {
      get: vi.fn(() => of(page)),
      book: vi.fn<PublicBookingService['book']>(() => result),
    };
    const c = component(api);
    expect(c.page()?.slots).toEqual([slot]);
    expect(c.subject).toBe('Project demo');
    expect(c.message).toBe('Existing project');
    c.selectedStart = slot.start;
    c.visitorName = 'Guest';
    c.visitorEmail = 'guest@example.com';
    c.submit();
    c.submit();
    expect(api.book).toHaveBeenCalledTimes(1);
    expect(c.submitting()).toBe(true);
    result.next({ id: 'saved', state: 'confirmed', requestedSlot: slot });
    expect(c.confirmed()?.id).toBe('saved');
    expect(c.submitting()).toBe(false);
  });
  it('reloads availability and keeps contact details after a slot conflict', () => {
    const api = {
      get: vi.fn(() => of(page)),
      book: vi.fn<PublicBookingService['book']>(() =>
        throwError(() => ({ status: 409 })),
      ),
    };
    const c = component(api);
    c.selectedStart = slot.start;
    c.visitorName = 'Guest';
    c.visitorEmail = 'guest@example.com';
    c.submit();
    expect(api.get).toHaveBeenCalledTimes(2);
    expect(c.selectedStart).toBe('');
    expect(c.visitorEmail).toBe('guest@example.com');
    expect(c.confirmed()).toBeUndefined();
    expect(c.error()).toContain('not accepted');
  });
  it('defaults to20m, switches every view without losing date, duration or timezone, and returns from details', () => {
    const api = { get: vi.fn(() => of(page)), book: vi.fn() };
    const c = component(api);
    expect(api.get).toHaveBeenCalledWith('alex', 20);
    expect(c.view).toBe('month');
    c.changeTimezone('America/New_York');
    c.selectDate('2027-01-12');
    c.chooseSlot(slot);
    c.visitorName = 'Guest';
    c.visitorEmail = 'guest@example.com';
    c.step = 'choose';
    for (const view of ['month', 'days', 'week'] as const) {
      c.setView(view);
      expect(c.view).toBe(view);
      expect(c.selectedDate).toBe('2027-01-12');
      expect(c.duration).toBe(20);
      expect(c.timezone).toBe('America/New_York');
    }
    expect(c.visitorName).toBe('Guest');
    expect(c.subject).toBe('Project demo');
    c.changeMonth(-1);
    expect(c.month).toBe('2026-12');
    c.changeMonth(1);
    expect(c.month).toBe('2027-01');
    c.changeWeek(1);
    expect(c.week).toBe('2027-01-19');
  });
  it('requests selected durations and ignores stale responses after a newer selection', () => {
    const pending = new Subject<typeof page>();
    const api = {
      get: vi
        .fn()
        .mockReturnValueOnce(of(page))
        .mockReturnValueOnce(pending)
        .mockReturnValueOnce(of({ ...page, durationMinutes: 60, slots: [] })),
      book: vi.fn(),
    };
    const c = component(api);
    c.changeDuration(10);
    c.changeDuration(60);
    pending.next({ ...page, durationMinutes: 10 });
    expect(c.duration).toBe(60);
    expect(c.page()?.slots).toEqual([]);
    expect(api.get).toHaveBeenLastCalledWith('alex', 60);
  });
  it('honours legacy server duration during rolling backend deployment', () => {
    const api = {
      get: vi.fn(() => of({ ...page, durationOptions: undefined })),
      book: vi.fn(),
    };
    const c = component(api);
    c.changeDuration(15);
    expect(c.duration).toBe(20);
    expect(c.page()?.durationOptions).toBeUndefined();
  });
  it('keeps a later selected date visible in each view and clamps pagination after duration changes', () => {
    const later = {
      start: '2027-02-15T10:00:00Z',
      end: '2027-02-15T10:20:00Z',
    };
    const api = {
      get: vi
        .fn()
        .mockReturnValueOnce(of({ ...page, slots: [slot, later] }))
        .mockReturnValueOnce(
          of({ ...page, durationMinutes: 60, slots: [later] }),
        ),
      book: vi.fn(),
    };
    const c = component(api);
    c.selectDate('2027-02-15');
    c.setView('week');
    expect(c.weeklyDays()).toContain('2027-02-15');
    c.setView('month');
    expect(c.month).toBe('2027-02');
    c.setView('days');
    expect(c.nextDays().map((day) => day.key)).toContain('2027-02-15');
    c.daysOffset = 30;
    c.changeDuration(60);
    expect(c.daysOffset).toBe(0);
    expect(c.nextDays()).toHaveLength(1);
  });
  it('collapses unpublished hours in the weekly timeline and keeps short targets usable', () => {
    const late = { start: '2027-01-12T18:00:00Z', end: '2027-01-12T18:10:00Z' };
    const c = component({
      get: () =>
        of({
          ...page,
          durationMinutes: 10,
          slots: [{ ...slot, end: '2027-01-12T10:10:00Z' }, late],
        }),
      book: vi.fn(),
    });
    c.changeTimezone('UTC');
    expect(c.timelineHours()).toEqual([10, 18]);
    expect(c.slotTop(late)).toBe(270);
    expect(c.slotHeight()).toBeGreaterThanOrEqual(44);
  });
  it('retains a private idempotency capability across an ambiguous response and reload', () => {
    const first = {
      get: vi.fn(() => of(page)),
      book: vi.fn<PublicBookingService['book']>(() =>
        throwError(() => ({ status: 0 })),
      ),
    };
    const c = component(first);
    c.selectedStart = slot.start;
    c.visitorName = 'Guest';
    c.visitorEmail = 'guest@example.com';
    c.submit();
    const request = first.book.mock.calls[0]?.[0];
    expect(request?.requestID?.length).toBe(64);
    c.subject = 'Edited after timeout';
    c.retryBooking();
    expect(first.book.mock.calls[1][0]).toEqual(request);
    const second = {
      get: vi.fn(() => of(page)),
      book: vi.fn<PublicBookingService['book']>(() =>
        of({
          id: 'same',
          state: 'confirmed',
          requestedSlot: slot,
          calendarInvitations: true,
        }),
      ),
    };
    const reloaded = component(second);
    expect(second.book).toHaveBeenCalledWith(request);
    expect(reloaded.confirmed()?.state).toBe('confirmed');
    expect(sessionStorage.getItem('bookius-pending:alex')).toBeNull();
  });
  it('shows pending without claiming confirmation and retries the same request', () => {
    const api = {
      get: vi.fn(() => of(page)),
      book: vi.fn<PublicBookingService['book']>(() =>
        of({ id: 'held', state: 'pending-calendar', requestedSlot: slot }),
      ),
    };
    const c = component(api);
    c.selectedStart = slot.start;
    c.visitorName = 'Guest';
    c.visitorEmail = 'guest@example.com';
    c.submit();
    expect(c.confirmed()?.state).toBe('pending-calendar');
    c.retryBooking();
    expect(api.book.mock.calls[1][0]).toEqual(api.book.mock.calls[0][0]);
    expect(c.subject).toBe('Project demo');
    expect(c.message).toBe('Existing project');
  });
  it.each([15, 60])(
    'recovers the actual %i minute confirmation independently of chooser defaults',
    (minutes) => {
      const bookedSlot = {
        ...slot,
        end: new Date(Date.parse(slot.start) + minutes * 60000).toISOString(),
      };
      sessionStorage.setItem(
        'bookius-pending:alex',
        JSON.stringify({
          requestID: 'a'.repeat(64),
          handle: 'alex',
          requestedSlot: bookedSlot,
          visitorName: 'Guest',
          visitorEmail: 'guest@example.com',
          subject: 'Demo',
          message: 'Context',
        }),
      );
      const c = component({
        get: vi.fn(() => of(page)),
        book: vi.fn(() =>
          of({
            id: 'recovered',
            state: 'confirmed',
            requestedSlot: bookedSlot,
          }),
        ),
      });
      expect(c.duration).toBe(20);
      expect(c.confirmedDuration()).toBe(minutes);
    },
  );
  it('allows correcting a definitively rejected attendee without reusing its poisoned request', () => {
    const book = vi
      .fn<PublicBookingService['book']>()
      .mockReturnValueOnce(throwError(() => ({ status: 400 })))
      .mockReturnValueOnce(
        of({ id: 'accepted', state: 'confirmed', requestedSlot: slot }),
      );
    const c = component({ get: vi.fn(() => of(page)), book });
    c.selectedStart = slot.start;
    c.visitorName = 'Guest';
    c.visitorEmail = 'x@';
    c.submit();
    expect(c.hasRetryRequest()).toBe(false);
    c.visitorEmail = 'valid@example.com';
    c.selectedStart = slot.start;
    c.submit();
    expect(book.mock.calls[1][0].visitorEmail).toBe('valid@example.com');
    expect(book.mock.calls[1][0].requestID).not.toBe(
      book.mock.calls[0][0].requestID,
    );
  });
});
