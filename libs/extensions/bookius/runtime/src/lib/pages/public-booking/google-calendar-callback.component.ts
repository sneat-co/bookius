import { Component, DestroyRef, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';
import { getAuth, onAuthStateChanged } from 'firebase/auth';
import { PublicBookingService } from '../../services/public-booking.service';

export interface GoogleReturn {
  state: string;
  code: string;
}
// The index's earliest script captures before application bootstrap/telemetry.
// This fallback also supports an independently hosted extension entry point.
export function captureGoogleReturn(): GoogleReturn {
  const target = window as Window & { __bookiusGoogleReturn?: GoogleReturn };
  const params = new URLSearchParams(location.search);
  const result = target.__bookiusGoogleReturn || {
    state: params.get('state') || '',
    code: params.get('code') || '',
  };
  delete target.__bookiusGoogleReturn;
  history.replaceState(null, '', location.pathname);
  return result;
}
@Component({
  selector: 'bookius-google-calendar-callback',
  imports: [RouterLink],
  template: ` <main style="max-width:40rem;margin:3rem auto;padding:1rem">
    <h1>Connect Google Calendar</h1>
    @if (busy()) {
      <p role="status">Completing your connection…</p>
    }
    @if (error()) {
      <p role="alert">{{ error() }}</p>
    }
    @if (!signedIn()) {
      <p>
        Waiting for your sign-in session. If you are signed out,
        <a href="/login" target="_blank" rel="noopener noreferrer"
          >sign in in another tab</a
        >, then return here. Keep this page open.
      </p>
    }
    @if (signedIn() && !busy()) {
      <button type="button" (click)="complete()">Retry connection</button>
    }
    <p><a routerLink="/">Return to your spaces</a></p>
  </main>`,
})
export class GoogleCalendarCallbackComponent {
  private readonly returned = captureGoogleReturn();
  private readonly api = inject(PublicBookingService);
  private readonly router = inject(Router);
  private readonly destroy = inject(DestroyRef);
  readonly error = signal('');
  readonly busy = signal(false);
  readonly signedIn = signal(false);
  private context?: { handle: string; binding: string; spaceType: string };
  constructor() {
    try {
      this.context =
        JSON.parse(
          sessionStorage.getItem(
            `bookius-google-state:${this.returned.state}`,
          ) || 'null',
        ) || undefined;
    } catch {
      this.error.set(
        'Connection context is unavailable. Return to settings and connect again.',
      );
    }
    if (!this.returned.state || !this.context?.binding) {
      this.error.set(
        'This connection expired or began in another browser. Return to booking settings and connect again.',
      );
      return;
    }
    const unsubscribe = onAuthStateChanged(getAuth(), (user) => {
      this.signedIn.set(!!user);
      if (user && !this.busy())
        void user
          .getIdToken()
          .then(() => this.complete())
          .catch(() =>
            this.error.set(
              'Unable to restore your sign-in session. Sign in again in another tab.',
            ),
          );
    });
    this.destroy.onDestroy(unsubscribe);
  }
  complete() {
    if (this.busy() || !this.signedIn() || !this.context?.binding) return;
    this.busy.set(true);
    this.error.set('');
    this.api
      .calendarComplete(
        this.returned.state,
        this.returned.code,
        this.context.binding,
      )
      .subscribe({
        next: (result) => {
          sessionStorage.removeItem(
            `bookius-google-state:${this.returned.state}`,
          );
          sessionStorage.removeItem(`bookius-google:${result.handle}`);
          this.returned.code = '';
          this.returned.state = '';
          void this.router.navigate(
            ['/space', result.spaceType, result.spaceID, 'personal-booking'],
            {
              queryParams: {
                handle: result.handle,
                ...(result.failed ? { googleError: '1' } : {}),
              },
              replaceUrl: true,
            },
          );
        },
        error: () => {
          this.busy.set(false);
          this.error.set(
            'The connection could not be completed. Retry here, or return to booking settings to start again.',
          );
        },
      });
  }
}
