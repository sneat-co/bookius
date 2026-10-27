import '@angular/compiler';
import { Injector, runInInjectionContext } from '@angular/core';
import { ActivatedRoute, convertToParamMap } from '@angular/router';
import { of, Subject } from 'rxjs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  PublicBookingService,
  PublicSlot,
} from '../../services/public-booking.service';
import { BookiusBookingSetupPageComponent } from './bookius-booking-setup-page.component';

describe('owner availability publishing', () => {
  afterEach(() => vi.restoreAllMocks());
  it('omits expired starts at submission while retaining original future busy and booked windows', () => {
    const loadedAt = Date.UTC(2026, 9, 27, 12);
    const clock = vi.spyOn(Date, 'now').mockReturnValue(loadedAt);
    const slot = (start: number): PublicSlot => ({
      start: new Date(start).toISOString(),
      end: new Date(start + 20 * 60000).toISOString(),
      timezone: 'Europe/Dublin',
    });
    const past = slot(loadedAt - 60 * 60000);
    const expiresWhileEditing = slot(loadedAt + 60000);
    const externallyBusy = slot(loadedAt + 60 * 60000);
    const alreadyBooked = slot(loadedAt + 120 * 60000);
    const original = [past, expiresWhileEditing, externallyBusy, alreadyBooked];
    const api = {
      bookings: vi.fn(() => of([])),
      ownerPage: vi.fn(() =>
        of({
          handle: 'alex',
          displayName: 'Alex',
          durationMinutes: 20,
          timezone: 'Europe/Dublin',
          slots: original,
        }),
      ),
      get: vi.fn(),
      publish: vi.fn<PublicBookingService['publish']>(
        () => new Subject<{ handle: string }>(),
      ),
    };
    const injector = Injector.create({
      providers: [
        { provide: PublicBookingService, useValue: api },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              pathFromRoot: [
                { paramMap: convertToParamMap({ spaceID: 'space-1' }) },
              ],
              queryParamMap: convertToParamMap({ handle: 'alex' }),
            },
          },
        },
      ],
    });
    const component = runInInjectionContext(
      injector,
      () => new BookiusBookingSetupPageComponent(),
    );
    component.load();
    expect(api.ownerPage).toHaveBeenCalledWith('alex');
    expect(api.get).not.toHaveBeenCalled();
    expect(component.slots()).toEqual(original);
    clock.mockReturnValue(loadedAt + 2 * 60000);
    component.publish();
    expect(api.publish).toHaveBeenCalledWith(
      expect.objectContaining({
        spaceID: 'space-1',
        handle: 'alex',
        slots: [externallyBusy, alreadyBooked],
      }),
    );
    expect(component.slots()).toEqual(original);
  });
});
