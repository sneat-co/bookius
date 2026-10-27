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
export interface PublicBooking {
  id: string;
  state: string;
  requestedSlot: PublicSlot;
}
export interface OwnerBooking {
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
  publish(page: PublicPage & { spaceID: string }) {
    return this.api.post<{ handle: string }>(
      'bookius/public_page_publish',
      page,
    );
  }
  book(request: {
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
