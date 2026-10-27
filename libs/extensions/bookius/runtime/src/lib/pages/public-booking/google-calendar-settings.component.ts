import { Component, effect, inject, input, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import {
  IonButton,
  IonCheckbox,
  IonItem,
  IonList,
  IonSelect,
  IonSelectOption,
} from '@ionic/angular';
import {
  CalendarStatus,
  PublicBookingService,
} from '../../services/public-booking.service';

@Component({
  selector: 'bookius-google-calendar-settings',
  imports: [
    FormsModule,
    IonButton,
    IonCheckbox,
    IonItem,
    IonList,
    IonSelect,
    IonSelectOption,
  ],
  template: `
    <h2>Google Calendar</h2>
    @if (busy()) {
      <p role="status">Updating calendar connection…</p>
    }
    @if (error()) {
      <p role="alert">{{ error() }}</p>
    }
    @if (status(); as connection) {
      @if (!connection.configured) {
        <p>Google Calendar connection is not configured yet.</p>
      } @else {
        @if (connection.connected) {
          <p>Connected to {{ connection.email }}.</p>
          @if (connection.reconnect) {
            <p>
              Google access is unavailable. Reconnect to resume conflict checks
              and invitations.
            </p>
          }
          @if (connection.pending) {
            <p>
              {{ connection.pending }} calendar booking(s) await confirmation.
              Retry them before changing calendars or disconnecting.
            </p>
          }
          <p>
            Confirmed calendar bookings must currently be managed in Google
            Calendar. Bookius cancellation is unavailable for those bookings.
          </p>
          @if (connection.pending) {
            <ion-button (click)="retry()" [disabled]="busy()"
              >Retry pending confirmations</ion-button
            >
          }
          <ion-select
            label="Calendar for invitations"
            labelPlacement="stacked"
            [(ngModel)]="writeCalendar"
            [disabled]="busy() || !!connection.pending"
          >
            @for (calendar of connection.calendars; track calendar.id) {
              @if (calendar.accessRole === 'owner') {
                <ion-select-option [value]="calendar.id"
                  >{{ calendar.summary
                  }}{{
                    calendar.primary ? ' (primary)' : ''
                  }}</ion-select-option
                >
              }
            }
          </ion-select>
          <h3>Calendars checked for conflicts</h3>
          <ion-list>
            @for (calendar of connection.calendars; track calendar.id) {
              <ion-item
                ><ion-checkbox
                  [checked]="conflicts.includes(calendar.id)"
                  (ionChange)="toggle(calendar.id, $event.detail.checked)"
                  [disabled]="busy() || !!connection.pending"
                  >{{ calendar.summary }}</ion-checkbox
                ></ion-item
              >
            }
          </ion-list>
          <ion-button
            (click)="save()"
            [disabled]="
              busy() ||
              !writeCalendar ||
              !conflicts.length ||
              !!connection.pending
            "
            >Save calendars</ion-button
          >
          <ion-button
            fill="outline"
            (click)="disconnect()"
            [disabled]="busy() || !!connection.pending"
            >Disconnect</ion-button
          >
          <p>
            Disconnecting keeps existing Google events. New bookings will use
            published availability alone.
          </p>
        } @else {
          <p>
            Connect to check busy times and request invitations for you and each
            visitor.
          </p>
        }
        <ion-button fill="outline" (click)="connect()" [disabled]="busy()">{{
          connection.connected
            ? 'Reconnect Google Calendar'
            : 'Connect Google Calendar'
        }}</ion-button>
      }
    }
    @if (!handle()) {
      <p>Publish or load your booking page to connect a calendar.</p>
    }
    @if (handle()) {
      <ion-button fill="clear" (click)="load()" [disabled]="busy()"
        >Refresh connection</ion-button
      >
    }
  `,
})
export class GoogleCalendarSettingsComponent {
  readonly handle = input.required<string>();
  private readonly api = inject(PublicBookingService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  readonly status = signal<CalendarStatus | undefined>(undefined);
  readonly busy = signal(false);
  readonly error = signal('');
  writeCalendar = '';
  conflicts: string[] = [];
  private lastHandle = '';
  constructor() {
    if (this.route.snapshot.queryParamMap.get('googleError'))
      this.error.set(
        'Google Calendar connection was not completed. You can connect again.',
      );
    effect(() => {
      const handle = this.handle();
      if (!handle || handle === this.lastHandle) return;
      this.lastHandle = handle;
      const state = this.route.snapshot.queryParamMap.get('googleState');
      const binding = sessionStorage.getItem(this.bindingKey());
      if (state && binding) {
        this.busy.set(true);
        this.api.calendarFinish(handle, state, binding).subscribe({
          next: () => {
            sessionStorage.removeItem(this.bindingKey());
            void this.router.navigate([], {
              relativeTo: this.route,
              queryParams: { googleState: null },
              queryParamsHandling: 'merge',
              replaceUrl: true,
            });
            this.busy.set(false);
            this.load();
          },
          error: () =>
            this.failed(
              'Connection was not completed. Connect again from this browser.',
            ),
        });
      } else {
        if (state)
          this.error.set(
            'Connection was not completed in this browser. Connect again.',
          );
        this.load();
      }
    });
  }
  private bindingKey() {
    return `bookius-google:${this.handle()}`;
  }
  private failed(message: string) {
    this.busy.set(false);
    this.error.set(message);
  }
  load() {
    if (!this.handle() || this.busy()) return;
    this.busy.set(true);
    this.api.calendarStatus(this.handle()).subscribe({
      next: (status) => {
        this.status.set(status);
        this.writeCalendar =
          status.writeCalendar ||
          status.calendars.find((c) => c.primary && c.accessRole === 'owner')
            ?.id ||
          '';
        this.conflicts = status.conflictCalendars?.length
          ? [...status.conflictCalendars]
          : this.writeCalendar
            ? [this.writeCalendar]
            : [];
        this.busy.set(false);
      },
      error: () =>
        this.failed(
          'Unable to load Google Calendar settings. Sign in as the booking page owner and retry.',
        ),
    });
  }
  connect() {
    if (this.busy()) return;
    const bytes = crypto.getRandomValues(new Uint8Array(32));
    const binding = Array.from(bytes, (b) =>
      b.toString(16).padStart(2, '0'),
    ).join('');
    sessionStorage.setItem(this.bindingKey(), binding);
    const spaceType =
      this.route.snapshot.pathFromRoot
        .map((r) => r.paramMap.get('spaceType'))
        .find(Boolean) || 'personal';
    this.busy.set(true);
    this.error.set('');
    this.api.calendarStart(this.handle(), binding, spaceType).subscribe({
      next: ({ url }) => location.assign(url),
      error: () =>
        this.failed(
          'Unable to start Google connection. Retry or check service configuration.',
        ),
    });
  }
  toggle(id: string, checked: boolean) {
    this.conflicts = checked
      ? [...new Set([...this.conflicts, id])]
      : this.conflicts.filter((c) => c !== id);
  }
  save() {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.api
      .calendarSelect(this.handle(), this.writeCalendar, this.conflicts)
      .subscribe({
        next: () => {
          this.busy.set(false);
          this.load();
        },
        error: () =>
          this.failed(
            'Unable to save calendars. Reconnect or retry pending bookings first.',
          ),
      });
  }
  retry() {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.api.calendarRetry(this.handle()).subscribe({
      next: () => {
        this.busy.set(false);
        this.load();
      },
      error: () =>
        this.failed(
          'Unable to retry confirmations. Reconnect Google Calendar and try again.',
        ),
    });
  }
  disconnect() {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.api.calendarDisconnect(this.handle()).subscribe({
      next: () => {
        this.busy.set(false);
        this.load();
      },
      error: () =>
        this.failed(
          'Unable to disconnect. Retry pending bookings first, then refresh the connection status.',
        ),
    });
  }
}
