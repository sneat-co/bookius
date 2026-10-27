import {
  IonHeader,
  IonToolbar,
  IonTitle,
  IonContent,
  IonButtons,
  IonBackButton,
  IonButton,
} from '@ionic/angular';
import { DatePipe } from '@angular/common';
import { Component, DestroyRef, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { getAuth, onAuthStateChanged } from 'firebase/auth';
import {
  PublicBooking,
  PublicBookingService,
} from '../../services/public-booking.service';
@Component({
  selector: 'bookius-upcoming-bookings',
  imports: [
    IonHeader,
    IonToolbar,
    IonTitle,
    IonContent,
    IonButtons,
    IonBackButton,
    IonButton,
    RouterLink,
    DatePipe,
  ],
  template: `<ion-header
      ><ion-toolbar
        ><ion-buttons slot="start"
          ><ion-back-button defaultHref="/" /></ion-buttons
        ><ion-title>My upcoming bookings</ion-title></ion-toolbar
      ></ion-header
    ><ion-content class="ion-padding"
      ><main style="max-width:40rem;margin:3rem auto;padding:1rem">
        <h1>My upcoming bookings</h1>
        @if (loading()) {
          <p role="status">Loading bookings…</p>
        }
        @if (error()) {
          <p role="alert">{{ error() }}</p>
        }
        @if (!signedIn()) {
          <a routerLink="/login">Sign in to see your bookings</a>
        }
        <ul>
          @for (booking of bookings(); track booking.id) {
            <li>
              <a
                [routerLink]="[
                  '/meet',
                  booking.handle,
                  'confirmation',
                  booking.id,
                ]"
                >{{ booking.displayName }} ·
                {{ booking.requestedSlot.start | date: 'medium' }}</a
              >
              <p>{{ booking.subject }} · {{ booking.state }}</p>
            </li>
          }
        </ul>
        @if (signedIn() && !loading() && !bookings().length) {
          <p>No upcoming bookings.</p>
        }
        <ion-button fill="clear" routerLink="/">Your spaces</ion-button>
      </main></ion-content
    >`,
})
export class UpcomingBookingsComponent {
  private readonly api = inject(PublicBookingService);
  private readonly destroy = inject(DestroyRef);
  readonly bookings = signal<PublicBooking[]>([]);
  readonly loading = signal(false);
  readonly signedIn = signal(false);
  readonly error = signal('');
  private authVersion = 0;
  constructor() {
    const unsubscribe = onAuthStateChanged(getAuth(), (user) => {
      const version = ++this.authVersion;
      this.bookings.set([]);
      this.error.set('');
      this.loading.set(false);
      this.signedIn.set(!!user);
      if (!user) {
        this.bookings.set([]);
        return;
      }
      this.loading.set(true);
      this.api.upcoming().subscribe({
        next: (list) => {
          if (version !== this.authVersion) return;
          this.bookings.set(list);
          this.loading.set(false);
        },
        error: () => {
          if (version !== this.authVersion) return;
          this.error.set(
            'Unable to load upcoming bookings. Retry after signing in with a verified contact.',
          );
          this.loading.set(false);
        },
      });
    });
    this.destroy.onDestroy(() => {
      this.authVersion++;
      unsubscribe();
    });
  }
}
