import '@angular/compiler';
import { TestBed } from '@angular/core/testing';
import {
  ActivatedRoute,
  convertToParamMap,
  provideRouter,
  Router,
} from '@angular/router';
import { SneatAuthStateService } from '@sneat/auth-core';
import { of, Subject, throwError } from 'rxjs';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  PublicBooking,
  PublicBookingService,
} from '../../services/public-booking.service';
import {
  GoogleCalendarCallbackComponent,
  captureGoogleReturn,
} from './google-calendar-callback.component';
import {
  BookingEmailSignInComponent,
  bookingReturnPath,
} from './booking-email-sign-in.component';
import { BookingFinaliseComponent } from './booking-finalise.component';
import { UpcomingBookingsComponent } from './upcoming-bookings.component';
import { bookiusPublicRoutes } from '../../bookius-routing';
const firebase = vi.hoisted(() => ({
  listener: undefined as
    | undefined
    | ((
        user: {
          uid: string;
          emailVerified: boolean;
          getIdToken: () => Promise<string>;
        } | null,
      ) => void),
  signIn: vi.fn(),
  validLink: vi.fn(() => true),
}));
vi.mock('firebase/auth', async (original) =>
  Object.assign({}, await original<Record<string, unknown>>(), {
    getAuth: () => ({}),
    onAuthStateChanged: (
      _auth: unknown,
      listener: typeof firebase.listener,
    ) => {
      firebase.listener = listener;
      return () => {
        firebase.listener = undefined;
      };
    },
    isSignInWithEmailLink: firebase.validLink,
    signInWithEmailLink: firebase.signIn,
  }),
);
const reference = 'a'.repeat(64);
const state = 's'.repeat(43);
const binding = 'b'.repeat(64);
const slot = { start: '2027-01-12T10:00:00Z', end: '2027-01-12T10:20:00Z' };
const details = {
  id: reference,
  handle: 'alex',
  displayName: 'Alex',
  state: 'awaiting-confirmation',
  requestedSlot: slot,
};
function setup(api: object) {
  TestBed.configureTestingModule({
    providers: [
      provideRouter([]),
      { provide: PublicBookingService, useValue: api },
      { provide: SneatAuthStateService, useValue: {} },
      {
        provide: ActivatedRoute,
        useValue: {
          snapshot: {
            paramMap: convertToParamMap({ reference }),
            queryParamMap: convertToParamMap({ handle: 'alex' }),
          },
        },
      },
    ],
  });
  const router = TestBed.inject(Router);
  vi.spyOn(router, 'navigate').mockResolvedValue(true);
  vi.spyOn(router, 'navigateByUrl').mockResolvedValue(true);
  return router;
}
describe('booking confirmation journey', () => {
  beforeEach(() => {
    TestBed.resetTestingModule();
    sessionStorage.clear();
    localStorage.clear();
    history.replaceState(null, '', '/');
    firebase.listener = undefined;
    firebase.signIn.mockReset();
    firebase.validLink.mockReturnValue(true);
    firebase.signIn.mockResolvedValue({ user: { uid: 'uid' } });
  });
  afterEach(() => {
    TestBed.resetTestingModule();
    vi.restoreAllMocks();
    history.replaceState(null, '', '/');
  });
  it('scrubs Google secrets before auth restoration and posts only after a token is ready', async () => {
    history.replaceState(
      null,
      '',
      `/google-calendar/callback?state=${state}&code=secret-code`,
    );
    sessionStorage.setItem(
      `bookius-google-state:${state}`,
      JSON.stringify({ handle: 'alex', binding, spaceType: 'personal' }),
    );
    const api = {
      calendarComplete: vi.fn(() =>
        of({
          handle: 'alex',
          spaceID: 'space-1',
          spaceType: 'personal',
          failed: false,
        }),
      ),
    };
    const router = setup(api);
    TestBed.createComponent(GoogleCalendarCallbackComponent);
    expect(location.search).toBe('');
    expect(api.calendarComplete).not.toHaveBeenCalled();
    firebase.listener?.(null);
    expect(api.calendarComplete).not.toHaveBeenCalled();
    let resolveToken: (value: string) => void = () => undefined;
    const token = new Promise<string>((resolve) => (resolveToken = resolve));
    firebase.listener?.({
      uid: 'owner',
      emailVerified: true,
      getIdToken: () => token,
    });
    expect(api.calendarComplete).not.toHaveBeenCalled();
    resolveToken('token');
    await token;
    await Promise.resolve();
    expect(api.calendarComplete).toHaveBeenCalledWith(
      state,
      'secret-code',
      binding,
    );
    expect(router.navigate).toHaveBeenCalledWith(
      ['/space', 'personal', 'space-1', 'personal-booking'],
      expect.objectContaining({ replaceUrl: true }),
    );
  });
  it('does not exchange a code in a new browser without the original binding', () => {
    history.replaceState(
      null,
      '',
      `/google-calendar/callback?state=${state}&code=secret`,
    );
    const api = { calendarComplete: vi.fn() };
    setup(api);
    const f = TestBed.createComponent(GoogleCalendarCallbackComponent);
    expect(api.calendarComplete).not.toHaveBeenCalled();
    expect(f.componentInstance.error()).toContain('another browser');
    expect(location.search).toBe('');
  });
  it('retains a failed Google request only in memory for explicit retry', async () => {
    history.replaceState(
      null,
      '',
      `/google-calendar/callback?state=${state}&code=secret`,
    );
    sessionStorage.setItem(
      `bookius-google-state:${state}`,
      JSON.stringify({ binding }),
    );
    const api = {
      calendarComplete: vi.fn(() =>
        throwError(() => new Error('secret response')),
      ),
    };
    setup(api);
    const f = TestBed.createComponent(GoogleCalendarCallbackComponent);
    firebase.listener?.({
      uid: 'owner',
      emailVerified: true,
      getIdToken: () => Promise.resolve('token'),
    });
    await Promise.resolve();
    await Promise.resolve();
    expect(f.componentInstance.error()).not.toContain('secret');
    f.componentInstance.complete();
    expect(api.calendarComplete).toHaveBeenCalledTimes(2);
    expect(location.search).toBe('');
    expect(JSON.stringify(sessionStorage)).not.toContain('secret');
  });
  it('uses the actual Bookius email route and requires typing the contact before native Firebase sign-in', async () => {
    const path = `/booking-finalise/${reference}?handle=alex`;
    const link = `https://book-online.app/booking-email-sign-in?returnTo=${encodeURIComponent(path)}&oobCode=private-code&mode=signIn&email=attacker@example.com`;
    history.replaceState(
      null,
      '',
      new URL(link).pathname + new URL(link).search,
    );
    const router = setup({});
    const route = bookiusPublicRoutes.find(
      (r) => r.path === 'booking-email-sign-in',
    );
    expect(await route?.loadComponent?.()).toBe(BookingEmailSignInComponent);
    const f = TestBed.createComponent(BookingEmailSignInComponent);
    f.detectChanges();
    await f.whenStable();
    expect(location.search).toBe('');
    expect(f.componentInstance.email).toBe('');
    expect(firebase.signIn).not.toHaveBeenCalled();
    const input = f.nativeElement.querySelector(
      'ion-input',
    ) as HTMLInputElement;
    input.value = 'visitor@example.com';
    input.dispatchEvent(
      new CustomEvent('ionInput', {
        bubbles: true,
        detail: { value: 'visitor@example.com' },
      }),
    );
    f.detectChanges();
    await f.whenStable();
    expect(f.componentInstance.email).toBe('visitor@example.com');
    await f.componentInstance.signIn();
    expect(f.componentInstance.error()).toBe('');
    expect(firebase.signIn).toHaveBeenCalledWith(
      expect.anything(),
      'visitor@example.com',
      expect.stringContaining('oobCode=private-code'),
    );
    expect(router.navigateByUrl).toHaveBeenCalledWith(path, {
      replaceUrl: true,
    });
  });
  it('rejects external or credential-bearing email return paths', () => {
    expect(
      bookingReturnPath(
        'https://book-online.app/booking-email-sign-in?returnTo=https://evil.example/',
      ),
    ).toBeUndefined();
    expect(
      bookingReturnPath(
        `https://book-online.app/booking-email-sign-in?returnTo=${encodeURIComponent(`/booking-finalise/${reference}?handle=alex&token=private`)}`,
      ),
    ).toBeUndefined();
  });
  it('finalises only after authenticated verification, then routes to the read-only shareable confirmation', () => {
    const result = new Subject<typeof details>();
    const api = {
      confirmation: vi.fn(() => of(details)),
      finalise: vi.fn(() => result),
    };
    const router = setup(api);
    TestBed.createComponent(BookingFinaliseComponent);
    expect(api.finalise).not.toHaveBeenCalled();
    firebase.listener?.({
      uid: 'visitor',
      emailVerified: true,
      getIdToken: () => Promise.resolve('token'),
    });
    expect(api.finalise).toHaveBeenCalledWith('alex', reference);
    result.next({ ...details, state: 'confirmed' });
    expect(router.navigate).toHaveBeenCalledWith(
      ['/meet', 'alex', 'confirmation', reference],
      { replaceUrl: true },
    );
  });
  it('never displays an old account response after signout or switching accounts', () => {
    const a = new Subject<PublicBooking[]>();
    const b = new Subject<PublicBooking[]>();
    const api = {
      upcoming: vi.fn().mockReturnValueOnce(a).mockReturnValueOnce(b),
    };
    setup(api);
    const f = TestBed.createComponent(UpcomingBookingsComponent);
    firebase.listener?.({
      uid: 'A',
      emailVerified: true,
      getIdToken: () => Promise.resolve('A'),
    });
    firebase.listener?.(null);
    a.next([{ ...details, subject: 'A private subject' }]);
    expect(f.componentInstance.bookings()).toEqual([]);
    firebase.listener?.({
      uid: 'B',
      emailVerified: true,
      getIdToken: () => Promise.resolve('B'),
    });
    b.next([{ ...details, id: 'B' }]);
    a.next([{ ...details, id: 'A' }]);
    expect(f.componentInstance.bookings()[0].id).toBe('B');
  });
  it('capture does not persist OAuth credentials', () => {
    history.replaceState(
      null,
      '',
      `/google-calendar/callback?state=${state}&code=secret`,
    );
    expect(captureGoogleReturn()).toEqual({ state, code: 'secret' });
    expect(location.href).not.toContain('secret');
    expect(sessionStorage.length).toBe(0);
  });
  it('uses only the locally entered booking email for same-browser one-click sign-in', async () => {
    const path = `/booking-finalise/${reference}?handle=alex`;
    localStorage.setItem(
      `bookius-contact-email:${reference}`,
      'visitor@example.com',
    );
    history.replaceState(
      null,
      '',
      `/booking-email-sign-in?returnTo=${encodeURIComponent(path)}&oobCode=private&mode=signIn&email=attacker@example.com`,
    );
    const router = setup({});
    TestBed.createComponent(BookingEmailSignInComponent);
    await Promise.resolve();
    await Promise.resolve();
    expect(firebase.signIn).toHaveBeenCalledWith(
      expect.anything(),
      'visitor@example.com',
      expect.stringContaining('oobCode=private'),
    );
    expect(router.navigateByUrl).toHaveBeenCalledWith(path, {
      replaceUrl: true,
    });
  });
});
