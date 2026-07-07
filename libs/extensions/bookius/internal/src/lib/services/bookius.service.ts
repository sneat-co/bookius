import { Injectable, inject } from '@angular/core';
import { SneatApiService } from '@sneat/api';
import {
  BookiusBookingDbo,
  BookiusBookingTypeDbo,
  BookiusCreateBookingRequest,
  BookiusCreateBookingTypeRequest,
  IBookiusService,
} from '@sneat/extension-bookius-contract';
import { Observable } from 'rxjs';

@Injectable()
export class BookiusService implements IBookiusService {
  private readonly sneatApiService = inject(SneatApiService);

  public createBookingType(
    request: BookiusCreateBookingTypeRequest,
  ): Observable<BookiusBookingTypeDbo> {
    return this.sneatApiService.post('bookius/booking_types_create', request);
  }

  public createBooking(
    request: BookiusCreateBookingRequest,
  ): Observable<BookiusBookingDbo> {
    return this.sneatApiService.post('bookius/bookings_create', request);
  }
}
