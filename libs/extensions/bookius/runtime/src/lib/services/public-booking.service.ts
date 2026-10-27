import { Injectable, inject } from '@angular/core';
import { getAuth } from 'firebase/auth';
import { defer, from, switchMap } from 'rxjs';
import { SneatApiService } from '@sneat/api';
export interface PublicSlot {
  start: string;
  end: string;
  timezone?: string;
}
export interface PublicPage {
  handle: string;
  displayName: string;
  durationMinutes: number;
  durationOptions?: number[];
  timezone: string;
  slots: PublicSlot[];
}
export interface CalendarStatus {
  configured: boolean;
  connected: boolean;
  reconnect: boolean;
  email?: string;
  writeCalendar?: string;
  conflictCalendars: string[];
  pending: number;
  calendars: {
    id: string;
    summary: string;
    accessRole: string;
    primary: boolean;
  }[];
}
export interface PublicBooking {
  handle?: string;
  displayName?: string;
  subject?: string;
  confirmationEmail?: string;
  holdUntil?: string;
  reservationActive?: boolean;
  calendarInvitations?: boolean;
  id: string;
  state: string;
  requestedSlot: PublicSlot;
}
export interface OwnerBooking {
  emailRetryNeedsAcknowledgement?: boolean;
  confirmationEmail?: string;
  state: string;
  ID: string;
  visitorName: string;
  visitorEmail: string;
  subject?: string;
  message?: string;
  requestedSlot: PublicSlot;
}
@Injectable({ providedIn: 'root' })
export class PublicBookingService {
  private readonly api = inject(SneatApiService);
  private get auth() {
    try {
      return getAuth();
    } catch {
      return undefined;
    }
  }
  private authenticated<T>(endpoint: string, body: unknown) {
    const auth = this.auth;
    if (!auth) return this.api.post<T>(endpoint, body);
    return defer(() => from(auth.authStateReady())).pipe(
      switchMap(() =>
        from(auth.currentUser?.getIdToken() || Promise.resolve('')),
      ),
      switchMap((token) => {
        if (token) this.api.setApiAuthToken(token);
        return this.api.post<T>(endpoint, body);
      }),
    );
  }
  confirmation(handle: string, reference: string) {
    return this.api.postAsAnonymous<PublicBooking>(
      'bookius/public_confirmation_get',
      { handle, reference },
    );
  }
  finalise(handle: string, reference: string) {
    return this.authenticated<PublicBooking>('bookius/booking_finalise', {
      handle,
      reference,
    });
  }
  upcoming() {
    return this.authenticated<PublicBooking[]>('bookius/upcoming_bookings', {});
  }
  sendConfirmation(
    handle: string,
    reference: string,
    allowDuplicateRisk = false,
  ) {
    return this.api.post<PublicBooking>('bookius/owner_confirmation_send', {
      handle,
      reference,
      allowDuplicateRisk,
    });
  }

  get(handle: string, durationMinutes?: number) {
    return this.api.postAsAnonymous<PublicPage>('bookius/public_page_get', {
      handle,
      ...(durationMinutes ? { durationMinutes } : {}),
    });
  }
  ownerPage(handle: string) {
    return this.api.post<PublicPage>('bookius/owner_page_get', { handle });
  }
  publish(page: PublicPage & { spaceID: string }) {
    return this.api.post<{ handle: string }>(
      'bookius/public_page_publish',
      page,
    );
  }
  calendarStatus(handle: string) {
    return this.api.post<CalendarStatus>('bookius/google_calendar_status', {
      handle,
    });
  }
  calendarStart(handle: string, binding: string, spaceType: string) {
    return this.api.post<{ url: string }>('bookius/google_calendar_start', {
      handle,
      binding,
      spaceType,
    });
  }
  calendarComplete(state: string, code: string, binding: string) {
    return this.authenticated<{
      handle: string;
      spaceID: string;
      spaceType: string;
      failed: boolean;
    }>('bookius/google_calendar_complete', { state, code, binding });
  }
  calendarSelect(
    handle: string,
    writeCalendar: string,
    conflictCalendars: string[],
  ) {
    return this.api.post('bookius/google_calendar_select', {
      handle,
      writeCalendar,
      conflictCalendars,
    });
  }
  calendarRetry(handle: string) {
    return this.api.post('bookius/google_calendar_retry', { handle });
  }
  calendarDisconnect(handle: string) {
    return this.api.post('bookius/google_calendar_disconnect', { handle });
  }
  book(request: {
    requestID?: string;
    handle: string;
    requestedSlot: PublicSlot;
    visitorName: string;
    visitorEmail: string;
    subject: string;
    message: string;
  }) {
    const auth = this.auth;
    if (!auth)
      return this.api.postAsAnonymous<PublicBooking>(
        'bookius/public_booking_create',
        request,
      );
    return defer(() => from(auth.authStateReady())).pipe(
      switchMap(() => {
        const user = auth.currentUser;
        if (!user)
          return this.api.postAsAnonymous<PublicBooking>(
            'bookius/public_booking_create',
            request,
          );
        return from(user.getIdToken()).pipe(
          switchMap((token) => {
            this.api.setApiAuthToken(token);
            return this.api.post<PublicBooking>(
              'bookius/public_booking_create',
              request,
            );
          }),
        );
      }),
    );
  }
  bookings(handle: string) {
    return this.api.post<OwnerBooking[]>('bookius/owner_bookings_list', {
      handle,
    });
  }
}
