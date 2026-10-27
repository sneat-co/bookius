import { Component, inject, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import {
  IonButton,
  IonContent,
  IonHeader,
  IonInput,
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
import {
  addDays,
  BookingDay,
  BookingView,
  dateKey,
  groupSlots,
  localMinutes,
  monthDays,
  weekDays,
} from './booking-calendar';
@Component({
  selector: 'bookius-public-booking-page',
  imports: [
    FormsModule,
    RouterLink,
    IonButton,
    IonContent,
    IonHeader,
    IonInput,
    IonSpinner,
    IonTextarea,
    IonTitle,
    IonToolbar,
  ],
  templateUrl: './bookius-public-booking-page.component.html',
  styleUrl: './bookius-public-booking-page.component.scss',
})
export class BookiusPublicBookingPageComponent {
  private readonly route = inject(ActivatedRoute);
  private readonly api = inject(PublicBookingService);
  private readonly router = inject(Router, { optional: true });
  readonly reference = this.route.snapshot.paramMap.get('reference') || '';
  private loadVersion = 0;
  private bookingRequest?: Parameters<PublicBookingService['book']>[0];
  private readonly content = viewChild(IonContent);
  readonly page = signal<PublicPage | undefined>(undefined);
  readonly loading = signal(false);
  readonly submitting = signal(false);
  readonly error = signal('');
  readonly confirmed = signal<PublicBooking | undefined>(undefined);
  readonly localTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  readonly handle = this.route.snapshot.paramMap.get('handle') || '';
  readonly weekdays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
  readonly views: { id: BookingView; label: string }[] = [
    { id: 'month', label: 'Month' },
    { id: 'days', label: 'Next days' },
    { id: 'week', label: 'Week' },
  ];
  readonly timezoneOptions = [
    ...new Set([
      this.localTimezone,
      'Europe/Dublin',
      'UTC',
      ...((
        Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
      ).supportedValuesOf?.('timeZone') ?? []),
    ]),
  ];
  timezone = this.localTimezone;
  duration = 20;
  view: BookingView = 'month';
  step: 'choose' | 'details' = 'choose';
  selectedDate = '';
  month = '';
  week = '';
  daysOffset = 0;
  subject =
    this.route.snapshot.queryParamMap.get('topic') ||
    this.route.snapshot.queryParamMap.get('subject') ||
    '';
  message = this.route.snapshot.queryParamMap.get('context') || '';
  selectedStart = '';
  visitorName = '';
  visitorEmail = '';
  constructor() {
    if (this.reference) {
      this.loadConfirmation();
      return;
    }

    const saved = sessionStorage.getItem(`bookius-pending:${this.handle}`);
    if (saved) {
      try {
        this.bookingRequest = JSON.parse(saved);
      } catch {
        sessionStorage.removeItem(`bookius-pending:${this.handle}`);
      }
      if (this.bookingRequest?.handle === this.handle) this.retryBooking();
    }
    this.load();
  }
  loadConfirmation() {
 this.error.set('');
    this.loading.set(true);
    this.api.confirmation(this.handle, this.reference).subscribe({
      next: (booking) => {
        this.confirmed.set(booking);
 this.error.set('');
        this.loading.set(false);
      },
      error: () => {
        this.loading.set(false);
        this.error.set(
          'This confirmation was not found. Check the complete link.',
        );
      },
    });
  }
  confirmationEmailText() {
    switch (this.confirmed()?.confirmationEmail) {
      case 'accepted':
        return 'Email accepted by our email provider. Check your inbox and spam folder.';
      case 'sending':
        return 'Email submission is in progress.';
      case 'uncertain':
        return 'Email acceptance is uncertain. The host can review or retry it.';
      case 'failed':
        return 'The email could not be submitted. The host can retry it.';
      default:
        return 'Email has not been sent for this booking.';
    }
  }
  load(preserveError = false) {
    if (this.reference) {
      this.loadConfirmation();
      return;
    }

    const version = ++this.loadVersion;
    this.loading.set(true);
    if (!preserveError) this.error.set('');
    this.api.get(this.handle, this.duration).subscribe({
      next: (page) => {
        if (version !== this.loadVersion) return;
        this.page.set(page);
        this.duration = page.durationMinutes;
        this.loading.set(false);
        if (
          this.selectedStart &&
          !page.slots.some((s) => s.start === this.selectedStart)
        )
          this.selectedStart = '';
        if (!this.selectedDate)
          this.selectedDate =
            this.days()[0]?.key ??
            dateKey(new Date().toISOString(), this.timezone);
        if (!this.month) this.month = this.selectedDate.slice(0, 7);
        if (!this.week) this.week = this.selectedDate;
        this.daysOffset = Math.min(
          this.daysOffset,
          Math.max(0, Math.floor((this.days().length - 1) / 3) * 3),
        );
      },
      error: () => {
        if (version !== this.loadVersion) return;
        this.duration = this.page()?.durationMinutes ?? this.duration;
        this.error.set(
          'This booking page is unavailable. Please check the link or try again later.',
        );
        this.loading.set(false);
      },
    });
  }
  changeDuration(value: number) {
    this.duration = Number(value);
    this.selectedStart = '';
    this.step = 'choose';
    this.load();
  }
  todayDate() {
    return dateKey(new Date().toISOString(), this.timezone);
  }
  changeTimezone(value: string) {
    this.timezone = value;
    if (this.selectedStart)
      this.selectedDate = dateKey(this.selectedStart, value);
    this.month = this.selectedDate.slice(0, 7);
    this.week = this.selectedDate;
    this.daysOffset = 0;
  }
  setView(view: BookingView) {
    this.view = view;
    this.month = this.selectedDate.slice(0, 7);
    this.week = this.selectedDate;
    const index = this.days().findIndex((day) => day.key === this.selectedDate);
    this.daysOffset = index < 0 ? 0 : Math.floor(index / 3) * 3;
  }
  private groupedSlots?: PublicSlot[];
  private groupedTimezone = '';
  private groupedDays: BookingDay[] = [];
  days() {
    const slots = this.page()?.slots;
    if (slots !== this.groupedSlots || this.timezone !== this.groupedTimezone) {
      this.groupedSlots = slots;
      this.groupedTimezone = this.timezone;
      this.groupedDays = groupSlots(slots ?? [], this.timezone);
    }
    return this.groupedDays;
  }
  slotsFor(key: string) {
    return this.days().find((day) => day.key === key)?.slots ?? [];
  }
  calendarDays() {
    return monthDays(this.month);
  }
  weeklyDays() {
    return weekDays(this.week || this.selectedDate);
  }
  nextDays() {
    return this.days().slice(this.daysOffset, this.daysOffset + 3);
  }
  changeMonth(delta: number) {
    const date = new Date(`${this.month}-01T12:00:00Z`);
    date.setUTCMonth(date.getUTCMonth() + delta);
    this.month = date.toISOString().slice(0, 7);
  }
  changeWeek(delta: number) {
    this.week = addDays(this.week, delta * 7);
  }
  selectDate(key: string) {
    this.selectedDate = key;
  }
  chooseSlot(slot: PublicSlot) {
    if (this.loading()) return;
    this.selectedStart = slot.start;
    this.selectedDate = dateKey(slot.start, this.timezone);
    this.step = 'details';
    this.error.set('');
    void this.content()?.scrollToTop(150);
  }
  backToTimes() {
    this.step = 'choose';
    void this.content()?.scrollToTop(150);
  }
  selectedSlot() {
    return this.page()?.slots.find((s) => s.start === this.selectedStart);
  }
  dayLabel(key: string, long = false) {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: 'UTC',
      weekday: long ? 'long' : 'short',
      month: long ? 'long' : 'short',
      day: 'numeric',
    }).format(new Date(`${key}T12:00:00Z`));
  }
  monthLabel() {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: 'UTC',
      month: 'long',
      year: 'numeric',
    }).format(new Date(`${this.month}-01T12:00:00Z`));
  }
  timeLabel(value: string) {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: this.timezone,
      hour: 'numeric',
      minute: '2-digit',
    }).format(new Date(value));
  }
  confirmedDuration() {
    const slot = this.confirmed()?.requestedSlot;
    return slot
      ? Math.round((Date.parse(slot.end) - Date.parse(slot.start)) / 60000)
      : 0;
  }
  slotLabel(slot: PublicSlot) {
    return `${this.dayLabel(dateKey(slot.start, this.timezone), true)}, ${this.timeLabel(slot.start)}–${this.timeLabel(slot.end)}`;
  }
  timelineHours() {
    const slots = this.weeklyDays().flatMap((key) => this.slotsFor(key));
    const hours = new Set<number>();
    for (const slot of slots) {
      const start = localMinutes(slot.start, this.timezone);
      const length = (Date.parse(slot.end) - Date.parse(slot.start)) / 60000;
      for (
        let hour = Math.floor(start / 60);
        hour * 60 < start + length;
        hour++
      )
        hours.add(hour);
    }
    return hours.size ? [...hours].sort((a, b) => a - b) : [9];
  }
  slotTop(slot: PublicSlot) {
    const minutes = localMinutes(slot.start, this.timezone);
    return (
      this.timelineHours().indexOf(Math.floor(minutes / 60)) * 270 +
      (minutes % 60) * 4.5
    );
  }
  slotHeight() {
    return Math.max(44, this.duration * 4.5 - 1);
  }
  hourLabel(hour: number) {
    return `${String(hour).padStart(2, '0')}:00`;
  }
  submit() {
    if (this.bookingRequest) {
      this.retryBooking();
      return;
    }
    const slot = this.selectedSlot();
    if (
      !slot ||
      this.loading() ||
      this.submitting() ||
      !this.visitorName.trim() ||
      !this.visitorEmail.trim()
    )
      return;
    this.error.set('');
    if (!this.bookingRequest)
      this.bookingRequest = {
        requestID: Array.from(crypto.getRandomValues(new Uint8Array(32)), (b) =>
          b.toString(16).padStart(2, '0'),
        ).join(''),
        handle: this.handle,
        requestedSlot: slot,
        visitorName: this.visitorName.trim(),
        visitorEmail: this.visitorEmail.trim(),
        subject: this.subject,
        message: this.message,
      };
    sessionStorage.setItem(
      `bookius-pending:${this.handle}`,
      JSON.stringify(this.bookingRequest),
    );
    this.retryBooking();
  }
  chooseAnotherTime() {
    void this.router?.navigate(['/meet', this.handle], { replaceUrl: true });
  }
  hasRetryRequest() {
    return !!this.bookingRequest;
  }
  retryBooking() {
    if (this.submitting()) return;
    if (!this.bookingRequest) return;
    this.submitting.set(true);
    this.api.book(this.bookingRequest).subscribe({
      next: (booking) => {
        this.confirmed.set(booking);
        const contact =
          this.bookingRequest?.visitorEmail || this.visitorEmail.trim();
        if (booking.id && contact)
          localStorage.setItem(`bookius-contact-email:${booking.id}`, contact);
        if (booking.id)
          void this.router?.navigate(
            ['/meet', this.handle, 'confirmation', booking.id],
            { replaceUrl: true },
          );
        if (booking.state !== 'pending-calendar') {
          sessionStorage.removeItem(`bookius-pending:${this.handle}`);
          this.bookingRequest = undefined;
        }
        this.submitting.set(false);
      },
      error: (error: { status?: number }) => {
        this.submitting.set(false);
        if (error?.status === 400 || error?.status === 409) {
          sessionStorage.removeItem(`bookius-pending:${this.handle}`);
          this.bookingRequest = undefined;
          this.selectedStart = '';
          this.step = 'choose';
          this.error.set(
            'This request was not accepted. Choose an available time and try again. Your details are saved.',
          );
          this.load(true);
          return;
        }
        this.error.set(
          'Booking could not be confirmed. Retry the same request to check its status. Your details are saved.',
        );
        this.load(true);
      },
    });
  }
}
