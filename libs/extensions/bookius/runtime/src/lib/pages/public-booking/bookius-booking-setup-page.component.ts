import { GoogleCalendarSettingsComponent } from './google-calendar-settings.component';
import { DatePipe } from '@angular/common';
import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import {
  IonButton,
  IonContent,
  IonHeader,
  IonInput,
  IonItem,
  IonList,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';
import {
  OwnerBooking,
  PublicBookingService,
  PublicSlot,
} from '../../services/public-booking.service';
@Component({
  selector: 'bookius-booking-setup-page',
  imports: [
    GoogleCalendarSettingsComponent,
    DatePipe,
    FormsModule,
    RouterLink,
    IonButton,
    IonContent,
    IonHeader,
    IonInput,
    IonItem,
    IonList,
    IonTitle,
    IonToolbar,
  ],
  template: ` <ion-header
      ><ion-toolbar
        ><ion-title>Personal booking page</ion-title></ion-toolbar
      ></ion-header
    >
    <ion-content class="ion-padding"
      ><main style="max-width:42rem;margin:auto">
        <a routerLink="../dashboard">Back to dashboard</a>
        <h1>Publish your available times</h1>
        <p>
          One handle per account. Visitors can confirm a published slot without
          signing in.
        </p>
        <p>Enter times in {{ timezone }} (your device timezone).</p>
        @if (error()) {
          <p role="alert">{{ error() }}</p>
        }
        <form #form="ngForm" (ngSubmit)="publish()">
          <ion-input
            label="Public handle"
            labelPlacement="stacked"
            name="handle"
            [(ngModel)]="handle"
            pattern="[a-z][a-z0-9-]{2,39}"
            required
            placeholder="your-name"
          />
          <ion-button
            type="button"
            fill="outline"
            (click)="load()"
            [disabled]="!handle || busy()"
            >Load page and bookings</ion-button
          >
          <ion-input
            label="Your display name"
            labelPlacement="stacked"
            name="displayName"
            [(ngModel)]="displayName"
            required
            maxlength="120"
          />
          <ion-input
            label="Meeting duration (minutes)"
            labelPlacement="stacked"
            type="number"
            name="duration"
            [(ngModel)]="durationMinutes"
            required
            min="5"
            max="480"
          />
          <h2>Available slots</h2>
          <ion-input
            label="New slot start"
            labelPlacement="stacked"
            type="datetime-local"
            name="start"
            [(ngModel)]="newStart"
          />
          <ion-button
            type="button"
            fill="outline"
            (click)="addSlot()"
            [disabled]="!newStart || busy()"
            >Add slot</ion-button
          >
          <ion-list>
            @for (slot of slots(); track slot.start) {
              <ion-item
                ><span>{{ slot.start | date: 'medium' }}</span
                ><ion-button
                  slot="end"
                  fill="clear"
                  type="button"
                  (click)="removeSlot(slot.start)"
                  >Remove</ion-button
                ></ion-item
              >
            }
          </ion-list>
          <p>
            Publishing replaces available slots. An empty list closes
            availability; existing bookings remain confirmed. Expired times are
            omitted when publishing.
          </p>
          <ion-button
            type="submit"
            expand="block"
            [disabled]="form.invalid || busy()"
            >{{ busy() ? 'Saving…' : 'Publish availability' }}</ion-button
          >
        </form>
        @if (publishedHandle()) {
          <p role="status">Availability saved.</p>
          <p>
            <a [routerLink]="['/meet', publishedHandle()]"
              >Open your booking page</a
            >
          </p>
          <p>Share: {{ shareUrl() }}</p>
          <p>
            Add ?topic=Your%20topic&amp;context=Your%20context to prefill
            meeting details.
          </p>
        }
        <bookius-google-calendar-settings [handle]="publishedHandle()" />
        <h2>Bookings</h2>
        @if (emailNotice()) {
          <p role="status">{{ emailNotice() }}</p>
        }
        @if (bookingsLoaded() && !bookings().length) {
          <p>No confirmed bookings.</p>
        }
        <ion-list>
          @for (booking of bookings(); track booking.ID) {
            <ion-item
              ><div>
                <h3>
                  {{ booking.requestedSlot.start | date: 'medium' }} ·
                  {{ booking.visitorName }}
                </h3>
                <p>Status: {{ booking.state }}</p>
                <p>{{ booking.visitorEmail }}</p>
                <p>{{ booking.subject }}</p>
                <p>{{ booking.message }}</p>
                <p>
                  Email status: {{ booking.confirmationEmail || 'not sent' }}
                </p>
                @if (
                  booking.emailRetryNeedsAcknowledgement ||
                  booking.confirmationEmail === 'uncertain'
                ) {
                  <label
                    ><input
                      type="checkbox"
                      [ngModel]="duplicateRisk()[booking.ID] || false"
                      (ngModelChange)="acknowledgeRisk(booking.ID, $event)"
                    />
                    Retrying an uncertain email may send a duplicate.</label
                  >
                }
                @if (
                  booking.state === 'confirmed' ||
                  booking.state === 'awaiting-confirmation'
                ) {
                  <ion-button
                    type="button"
                    fill="outline"
                    (click)="sendConfirmation(booking)"
                    [disabled]="busy()"
                    >Send confirmation email</ion-button
                  >
                }
              </div></ion-item
            >
          }
        </ion-list>
      </main></ion-content
    >`,
})
export class BookiusBookingSetupPageComponent {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(PublicBookingService);
  readonly timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  private readonly spaceID =
    this.route.snapshot.pathFromRoot
      .map((r) => r.paramMap.get('spaceID'))
      .find(Boolean) || '';
  readonly duplicateRisk = signal<Record<string, boolean>>({});
  readonly emailNotice = signal('');
  handle = this.route.snapshot.queryParamMap.get('handle') || '';
  displayName = '';
  durationMinutes = 30;
  newStart = '';
  readonly slots = signal<PublicSlot[]>([]);
  readonly error = signal('');
  readonly busy = signal(false);
  readonly publishedHandle = signal(this.handle);
  readonly bookings = signal<OwnerBooking[]>([]);
  readonly bookingsLoaded = signal(false);
  shareUrl() {
    return `${globalThis.location?.origin || ''}/meet/${encodeURIComponent(this.publishedHandle())}`;
  }
  addSlot() {
    const start = new Date(this.newStart);
    const duration = Number(this.durationMinutes);
    if (
      !Number.isFinite(start.getTime()) ||
      start.getTime() <= Date.now() ||
      duration < 5 ||
      duration > 480
    ) {
      this.error.set(
        'Choose a future time and a duration from 5 to 480 minutes.',
      );
      return;
    }
    const end = new Date(start.getTime() + duration * 60000);
    if (
      this.slots().some(
        (s) => start < new Date(s.end) && new Date(s.start) < end,
      )
    ) {
      this.error.set('That slot overlaps another slot.');
      return;
    }
    this.slots.update((slots) =>
      [
        ...slots,
        {
          start: start.toISOString(),
          end: end.toISOString(),
          timezone: this.timezone,
        },
      ].sort((a, b) => a.start.localeCompare(b.start)),
    );
    this.newStart = '';
    this.error.set('');
  }
  removeSlot(start: string) {
    this.slots.update((slots) => slots.filter((s) => s.start !== start));
  }
  load() {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.bookingsLoaded.set(false);
    this.api.bookings(this.handle).subscribe({
      next: (bookings) => {
        this.bookings.set(bookings);
        this.bookingsLoaded.set(true);
        this.api.ownerPage(this.handle).subscribe({
          next: (page) => {
            this.displayName = page.displayName;
            this.durationMinutes = page.durationMinutes;
            this.slots.set(page.slots);
            this.busy.set(false);
            this.publishedHandle.set(page.handle);
          },
          error: () => {
            this.busy.set(false);
            this.error.set('Unable to load availability.');
          },
        });
      },
      error: () => {
        this.busy.set(false);
        this.error.set(
          'Unable to load this page. Sign in as its owner, or publish a new handle.',
        );
      },
    });
  }
  acknowledgeRisk(id: string, value: boolean) {
    this.duplicateRisk.update((values) => ({ ...values, [id]: value }));
  }
  sendConfirmation(booking: OwnerBooking) {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.emailNotice.set('');
    const acknowledged = !!this.duplicateRisk()[booking.ID];
    this.acknowledgeRisk(booking.ID, false);
    this.api.sendConfirmation(this.handle, booking.ID, acknowledged).subscribe({
      next: (result) => {
        this.api.bookings(this.handle).subscribe({
          next: (list) => {
            this.bookings.set(list);
            this.busy.set(false);
            this.emailNotice.set(
              result.confirmationEmail === 'accepted'
                ? 'Contact email accepted by our provider. Inbox delivery is not verified.'
                : `Email status: ${result.confirmationEmail || 'not sent'}`,
            );
          },
          error: () => {
            this.busy.set(false);
            this.error.set(
              'Email status could not be refreshed. Retry loading bookings.',
            );
          },
        });
      },
      error: () => {
        this.busy.set(false);
        this.error.set('Unable to send email. Check booking status and retry.');
      },
    });
  }
  publish() {
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.api
      .publish({
        spaceID: this.spaceID,
        handle: this.handle,
        displayName: this.displayName,
        durationMinutes: Number(this.durationMinutes),
        timezone: this.timezone,
        slots: this.slots().filter(
          (slot) => Date.parse(slot.start) > Date.now(),
        ),
      })
      .subscribe({
        next: (result) => {
          this.publishedHandle.set(result.handle);
          this.handle = result.handle;
          this.busy.set(false);
          this.load();
        },
        error: () => {
          this.busy.set(false);
          this.error.set(
            'Unable to publish. Check your details and sign in as a member of this space. The handle may belong to another account, or your account may already have a handle.',
          );
        },
      });
  }
}
