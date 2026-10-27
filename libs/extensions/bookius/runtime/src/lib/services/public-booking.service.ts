import { Injectable, inject } from '@angular/core';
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
  calendarInvitations?: boolean;
  id: string;
  state: string;
  requestedSlot: PublicSlot;
}
export interface OwnerBooking {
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
  calendarFinish(handle: string, state: string, binding: string) {
    return this.api.post('bookius/google_calendar_finish', {
      handle,
      state,
      binding,
    });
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
    return this.api.postAsAnonymous<PublicBooking>(
      'bookius/public_booking_create',
      request,
    );
  }
  bookings(handle: string) {
    return this.api.post<OwnerBooking[]>('bookius/owner_bookings_list', {
      handle,
    });
  }
}
