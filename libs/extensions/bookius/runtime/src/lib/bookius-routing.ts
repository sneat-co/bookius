import { Route } from '@angular/router';

export const bookiusRoutes: Route[] = [
  {
    path: '',
    pathMatch: 'full',
    redirectTo: 'dashboard',
  },
  {
    path: 'dashboard',
    data: { title: 'Bookius' },
    loadComponent: () =>
      import('./pages/dashboard/bookius-dashboard-page.component').then(
        (m) => m.BookiusDashboardPageComponent,
      ),
  },
  {
    path: 'personal-booking',
    loadComponent: () =>
      import('./pages/public-booking/bookius-booking-setup-page.component').then(
        (m) => m.BookiusBookingSetupPageComponent,
      ),
    data: { title: 'Personal booking page' },
  },
  {
    path: 'booking-types',
    data: { title: 'Booking types' },
    loadComponent: () =>
      import('./pages/booking-types/bookius-booking-types-page.component').then(
        (m) => m.BookiusBookingTypesPageComponent,
      ),
  },
  {
    path: 'bookings',
    data: { title: 'Bookings' },
    loadComponent: () =>
      import('./pages/bookings/bookius-bookings-page.component').then(
        (m) => m.BookiusBookingsPageComponent,
      ),
  },
  {
    path: 'onboarding/small-business',
    data: { title: 'Small business setup' },
    loadComponent: () =>
      import('./pages/onboarding/bookius-small-business-onboarding-page.component').then(
        (m) => m.BookiusSmallBusinessOnboardingPageComponent,
      ),
  },
];

export const bookiusPublicRoutes: Route[] = [
  {
    path: 'booking-email-sign-in',
    loadComponent: () =>
      import('./pages/public-booking/booking-email-sign-in.component').then(
        (m) => m.BookingEmailSignInComponent,
      ),
  },
  {
    path: 'booking-finalise/:reference',
    loadComponent: () =>
      import('./pages/public-booking/booking-finalise.component').then(
        (m) => m.BookingFinaliseComponent,
      ),
  },
  {
    path: 'my-bookings',
    loadComponent: () =>
      import('./pages/public-booking/upcoming-bookings.component').then(
        (m) => m.UpcomingBookingsComponent,
      ),
  },
  {
    path: 'google-calendar/callback',
    loadComponent: () =>
      import('./pages/public-booking/google-calendar-callback.component').then(
        (m) => m.GoogleCalendarCallbackComponent,
      ),
    data: { title: 'Connect Google Calendar' },
  },
  {
    path: 'meet/:handle/confirmation/:reference',
    loadComponent: () =>
      import('./pages/public-booking/bookius-public-booking-page.component').then(
        (m) => m.BookiusPublicBookingPageComponent,
      ),
  },
  {
    path: 'meet/:handle',
    loadComponent: () =>
      import('./pages/public-booking/bookius-public-booking-page.component').then(
        (m) => m.BookiusPublicBookingPageComponent,
      ),
    data: { title: 'Book a meeting' },
  },
];
