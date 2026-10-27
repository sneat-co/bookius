import {
  IonHeader,
  IonToolbar,
  IonTitle,
  IonContent,
  IonButtons,
  IonBackButton,
  IonButton,
} from '@ionic/angular';
import { Component, DestroyRef, inject, signal } from '@angular/core';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { getAuth, onAuthStateChanged } from 'firebase/auth';
import {
  PublicBooking,
  PublicBookingService,
} from '../../services/public-booking.service';
@Component({
  selector: 'bookius-booking-finalise',
  imports: [
    IonHeader,
    IonToolbar,
    IonTitle,
    IonContent,
    IonButtons,
    IonBackButton,
    IonButton,
    RouterLink,
  ],
  template: `<ion-header
      ><ion-toolbar
        ><ion-buttons slot="start"
          ><ion-back-button defaultHref="/" /></ion-buttons
        ><ion-title>Confirm your booking</ion-title></ion-toolbar
      ></ion-header
    ><ion-content class="ion-padding"
      ><main style="max-width:40rem;margin:3rem auto;padding:1rem">
        <h1>Confirm your booking</h1>
        @if (booking(); as details) {
          <p>{{ details.displayName }} · {{ details.subject }}</p>
          <p>
            {{ details.requestedSlot.start }} – {{ details.requestedSlot.end }}
          </p>
          <p>Status: {{ details.state }}</p>
        }
        @if (error()) {
          <p role="alert">{{ error() }}</p>
        }
        @if (!ready()) {
          <p>
            Sign in with the email used for this booking. The email sign-in link
            verifies that contact.
          </p>
          <a routerLink="/login">Sign in</a>
        }
        <ion-button
          type="button"
          (click)="finalise()"
          [disabled]="!ready() || busy()"
        >
          {{ busy() ? 'Confirming…' : 'Finalise booking' }}
        </ion-button>
        <p>
          Your original 15-minute reservation may have expired. We will check
          whether the time is still available.
        </p>
        <p><a routerLink="/my-bookings">My upcoming bookings</a></p>
        <p><a [routerLink]="['/meet', handle]">Choose another time</a></p>
      </main></ion-content
    >`,
})
export class BookingFinaliseComponent {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private autoAttempted = false;
  private readonly api = inject(PublicBookingService);
  private readonly destroy = inject(DestroyRef);
  readonly handle = this.route.snapshot.queryParamMap.get('handle') || '';
  readonly reference = this.route.snapshot.paramMap.get('reference') || '';
  readonly booking = signal<PublicBooking | undefined>(undefined);
  readonly ready = signal(false);
  readonly busy = signal(false);
  readonly error = signal('');
  constructor() {
    this.api.confirmation(this.handle, this.reference).subscribe({
      next: (b) => {
        this.booking.set(b);
        this.autoFinalise();
      },
      error: () =>
        this.error.set('Booking not found. Check the complete link.'),
    });
    const unsubscribe = onAuthStateChanged(getAuth(), (user) => {
      this.ready.set(!!user?.emailVerified);
      this.autoFinalise();
    });
    this.destroy.onDestroy(unsubscribe);
  }
  private autoFinalise() {
    if (this.ready() && this.booking() && !this.autoAttempted) {
      this.autoAttempted = true;
      this.finalise();
    }
  }
  finalise() {
    if (!this.ready() || this.busy()) return;
    this.busy.set(true);
    this.error.set('');
    this.api.finalise(this.handle, this.reference).subscribe({
      next: (b) => {
        this.booking.set(b);
        this.busy.set(false);
        if (b.state === 'confirmed' || b.state === 'pending-calendar')
          void this.router.navigate(
            ['/meet', this.handle, 'confirmation', b.id],
            { replaceUrl: true },
          );
      },
      error: () => {
        this.busy.set(false);
        this.error.set(
          'This booking could not be confirmed. Sign in with the matching contact, or choose another available time.',
        );
      },
    });
  }
}
