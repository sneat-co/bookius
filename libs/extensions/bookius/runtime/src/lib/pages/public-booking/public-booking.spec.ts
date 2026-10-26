import '@angular/compiler';
import { Injector, runInInjectionContext } from '@angular/core';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { SneatApiService } from '@sneat/api';
import { of, Subject, throwError } from 'rxjs';
import { describe, it, expect, vi } from 'vitest';
import { PublicBookingService } from '../../services/public-booking.service';
import { BookiusPublicBookingPageComponent } from './bookius-public-booking-page.component';
const slot = {
  start: '2027-01-12T10:00:00Z',
  end: '2027-01-12T10:30:00Z',
  timezone: 'Europe/Dublin',
};
const page = {
  handle: 'alex',
  displayName: 'Alex',
  durationMinutes: 30,
  timezone: 'Europe/Dublin',
  slots: [slot],
};
describe('public booking', () => {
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
    const result = new Subject();
    const api = { get: vi.fn(() => of(page)), book: vi.fn(() => result) };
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
      book: vi.fn(() => throwError(() => new Error('409'))),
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
    expect(c.error()).toContain('could not be confirmed');
  });
});
