import { DatePipe } from '@angular/common';
import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute } from '@angular/router';
import {
  IonButton,
  IonContent,
  IonHeader,
  IonInput,
  IonItem,
  IonList,
  IonRadio,
  IonRadioGroup,
  IonSpinner,
  IonTextarea,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';
import {
  PublicBooking,
  PublicBookingService,
  PublicPage,
  PublicSlot,
} from '../../services/public-booking.service';

@Component({
  selector: 'bookius-public-booking-page',
  imports: [
    DatePipe,
    FormsModule,
    IonButton,
    IonContent,
    IonHeader,
    IonInput,
    IonItem,
    IonList,
    IonRadio,
    IonRadioGroup,
    IonSpinner,
    IonTextarea,
    IonTitle,
    IonToolbar,
  ],
  template: ` <ion-header
      ><ion-toolbar
        ><ion-title>Book a meeting</ion-title></ion-toolbar
      ></ion-header
    >
    <ion-content class="ion-padding">
      <main style="max-width: 42rem; margin: auto">
        @if (loading()) {
          <p><ion-spinner /> Loading availability…</p>
        }
        @if (error()) {
          <p role="alert">{{ error() }}</p>
        }
        @if (confirmed(); as booking) {
          <h1>Booking confirmed</h1>
          <p>Your meeting with {{ page()?.displayName }} is booked.</p>
          <p>
            {{ booking.requestedSlot.start | date: 'fullDate' }} ·
            {{ booking.requestedSlot.start | date: 'shortTime' }}–{{
              booking.requestedSlot.end | date: 'shortTime'
            }}
            ({{ localTimezone }})
          </p>
          <p>Reference: {{ booking.id }}</p>
          <p>Please save these details. No email invitation has been sent.</p>
        } @else if (page(); as profile) {
          <h1>Meet {{ profile.displayName }}</h1>
          <p>
            {{ profile.durationMinutes }} minutes. Times shown in
            {{ localTimezone }}.
          </p>
          @if (!profile.slots.length) {
            <p>No available slots right now. Please check back later.</p>
          } @else {
            <form #form="ngForm" (ngSubmit)="submit()">
              <h2>Choose a time</h2>
              <ion-radio-group name="slot" [(ngModel)]="selectedStart" required>
                <ion-list>
                  @for (slot of profile.slots; track slot.start) {
                    <ion-item
                      ><ion-radio [value]="slot.start"
                        >{{ slot.start | date: 'EEE, d MMM y' }} ·
                        {{ slot.start | date: 'shortTime' }}–{{
                          slot.end | date: 'shortTime'
                        }}</ion-radio
                      ></ion-item
                    >
                  }
                </ion-list>
              </ion-radio-group>
              <h2>Your details</h2>
              <ion-input
                label="Name"
                labelPlacement="stacked"
                name="name"
                autocomplete="name"
                [(ngModel)]="visitorName"
                required
                maxlength="120"
              />
              <ion-input
                label="Email"
                labelPlacement="stacked"
                name="email"
                type="email"
                autocomplete="email"
                [(ngModel)]="visitorEmail"
                required
                email
                maxlength="254"
              />
              <ion-input
                label="Topic"
                labelPlacement="stacked"
                name="subject"
                [(ngModel)]="subject"
                maxlength="300"
              />
              <ion-textarea
                label="Context (optional)"
                labelPlacement="stacked"
                name="message"
                [(ngModel)]="message"
                maxlength="4000"
              />
              <ion-button
                type="submit"
                expand="block"
                [disabled]="form.invalid || !selectedStart || submitting()"
              >
                @if (submitting()) {
                  <ion-spinner />
                }
                Confirm booking</ion-button
              >
            </form>
          }
        } @else if (!loading()) {
          <ion-button (click)="load()">Try again</ion-button>
        }
      </main>
    </ion-content>`,
})
export class BookiusPublicBookingPageComponent {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(PublicBookingService);
  readonly page = signal<PublicPage | undefined>(undefined);
  readonly loading = signal(false);
  readonly submitting = signal(false);
  readonly error = signal('');
  readonly confirmed = signal<PublicBooking | undefined>(undefined);
  readonly localTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  readonly handle = this.route.snapshot.paramMap.get('handle') || '';
  subject =
    this.route.snapshot.queryParamMap.get('topic') ||
    this.route.snapshot.queryParamMap.get('subject') ||
    '';
  message = this.route.snapshot.queryParamMap.get('context') || '';
  selectedStart = '';
  visitorName = '';
  visitorEmail = '';
  constructor() {
    this.load();
  }
  load() {
    this.loading.set(true);
    this.error.set('');
    this.api.get(this.handle).subscribe({
      next: (page) => {
        this.page.set(page);
        this.loading.set(false);
      },
      error: () => {
        this.error.set(
          'This booking page is unavailable. Please check the link or try again later.',
        );
        this.loading.set(false);
      },
    });
  }
  submit() {
    const slot: PublicSlot | undefined = this.page()?.slots.find(
      (s) => s.start === this.selectedStart,
    );
    if (
      !slot ||
      this.submitting() ||
      !this.visitorName.trim() ||
      !this.visitorEmail.trim()
    )
      return;
    this.submitting.set(true);
    this.error.set('');
    this.api
      .book({
        handle: this.handle,
        requestedSlot: slot,
        visitorName: this.visitorName.trim(),
        visitorEmail: this.visitorEmail.trim(),
        subject: this.subject,
        message: this.message,
      })
      .subscribe({
        next: (booking) => {
          this.confirmed.set(booking);
          this.submitting.set(false);
        },
        error: () => {
          this.submitting.set(false);
          this.selectedStart = '';
          this.load();
          this.error.set(
            'Booking could not be confirmed. The slot may have been taken. Choose an available time and try again.',
          );
        },
      });
  }
}
