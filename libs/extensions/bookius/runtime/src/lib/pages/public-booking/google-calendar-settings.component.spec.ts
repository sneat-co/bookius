import '@angular/compiler';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, Router } from '@angular/router';
import { of, throwError } from 'rxjs';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PublicBookingService } from '../../services/public-booking.service';
import { GoogleCalendarSettingsComponent } from './google-calendar-settings.component';

describe('Google Calendar settings', () => {
  beforeEach(() => {
    TestBed.resetTestingModule();
    sessionStorage.clear();
  });
  function settings(connected = false, state = '') {
    const status = {
      configured: true,
      connected,
      reconnect: false,
      email: 'owner@example.com',
      writeCalendar: '',
      conflictCalendars: [],
      pending: 0,
      calendars: connected
        ? [{ id: 'main', summary: 'Main', accessRole: 'owner', primary: true }]
        : [],
    };
    const api = {
      calendarStatus: vi.fn(() => of(status)),
      calendarStart: vi.fn(() => throwError(() => new Error('unconfigured'))),
      calendarFinish: vi.fn(() => of({ ok: true })),
      calendarSelect: vi.fn(() => of({ ok: true })),
      calendarDisconnect: vi.fn(() => of({ ok: true })),
      calendarRetry: vi.fn(() => of({ ok: true })),
    };
    const router = { navigate: vi.fn(() => Promise.resolve(true)) };
    TestBed.configureTestingModule({
      imports: [GoogleCalendarSettingsComponent],
      providers: [
        { provide: PublicBookingService, useValue: api },
        { provide: Router, useValue: router },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: {
              pathFromRoot: [
                { paramMap: convertToParamMap({ spaceType: 'personal' }) },
              ],
              queryParamMap: convertToParamMap(
                state ? { googleState: state } : {},
              ),
            },
          },
        },
      ],
    });
    const fixture = TestBed.createComponent(GoogleCalendarSettingsComponent);
    fixture.componentRef.setInput('handle', 'alex');
    fixture.detectChanges();
    return { fixture, c: fixture.componentInstance, api, status, router };
  }
  it('loads configuration and surfaces connection errors without leaving the page', () => {
    const { c, api } = settings();
    expect(api.calendarStatus).toHaveBeenCalledWith('alex');
    c.connect();
    expect(c.busy()).toBe(false);
    expect(c.error()).toContain('Unable to start');
    expect(sessionStorage.getItem('bookius-google:alex')?.length).toBe(64);
  });
  it('finishes a cold OAuth return using the original browser binding and scrubs the state URL', () => {
    sessionStorage.setItem(
      'bookius-google:alex',
      'original-browser-capability',
    );
    const { api, router } = settings(false, 'opaque-state');
    expect(api.calendarFinish).toHaveBeenCalledWith(
      'alex',
      'opaque-state',
      'original-browser-capability',
    );
    expect(router.navigate).toHaveBeenCalled();
    expect(sessionStorage.getItem('bookius-google:alex')).toBeNull();
  });
  it('selects the owned primary calendar and saves both conflict and invitation settings', () => {
    const { c, api } = settings(true);
    expect(c.writeCalendar).toBe('main');
    expect(c.conflicts).toEqual(['main']);
    c.save();
    expect(api.calendarSelect).toHaveBeenCalledWith('alex', 'main', ['main']);
    c.retry();
    expect(api.calendarRetry).toHaveBeenCalledWith('alex');
  });
});
