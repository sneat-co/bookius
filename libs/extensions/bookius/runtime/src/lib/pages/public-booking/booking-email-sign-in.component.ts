import {
  IonHeader,
  IonToolbar,
  IonTitle,
  IonContent,
  IonButtons,
  IonBackButton,
  IonButton,
  IonInput,
  IonItem,
} from '@ionic/angular';
import { SneatAuthStateService } from '@sneat/auth-core';
import { Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import {
  getAuth,
  isSignInWithEmailLink,
  signInWithEmailLink,
} from 'firebase/auth';
export function bookingReturnPath(link: string): string | undefined {
  try {
    let url = new URL(link);
    for (let i = 0; i < 3; i++) {
      const path = url.searchParams.get('returnTo');
      if (
        path &&
        /^\/booking-finalise\/(?:[a-f0-9]{64}|[A-Za-z0-9_-]{32})\?handle=[a-z][a-z0-9-]{2,39}$/.test(
          path,
        )
      )
        return path;
      const nested =
        url.searchParams.get('continueUrl') || url.searchParams.get('link');
      if (!nested) return undefined;
      url = new URL(nested, 'https://book-online.app');
      if (
        url.origin !== 'https://book-online.app' &&
        url.hostname !== 'sneat-eur3-1.firebaseapp.com'
      )
        return undefined;
    }
  } catch {
    return undefined;
  }
  return undefined;
}
@Component({
  selector: 'bookius-email-sign-in',
  imports: [
    IonHeader,
    IonToolbar,
    IonTitle,
    IonContent,
    IonButtons,
    IonBackButton,
    IonButton,
    IonInput,
    IonItem,
    FormsModule,
    RouterLink,
  ],
  template: `<ion-header
      ><ion-toolbar
        ><ion-buttons slot="start"
          ><ion-back-button defaultHref="/" /></ion-buttons
        ><ion-title>Confirm your contact</ion-title></ion-toolbar
      ></ion-header
    ><ion-content class="ion-padding"
      ><main style="max-width:40rem;margin:3rem auto;padding:1rem">
        <h1>Confirm your contact</h1>
        <p>
          Enter the email address used for this booking. We will sign you into
          your account, and confirm this booking.
        </p>
        <form (ngSubmit)="signIn()">
          <ion-item
            ><ion-input
              label="Email"
              labelPlacement="stacked"
              name="email"
              type="email"
              required
              [(ngModel)]="email"
              [disabled]="busy()"
              autocomplete="email" /></ion-item
          ><ion-button type="submit" [disabled]="busy() || !email.trim()">
            {{ busy() ? 'Signing in…' : 'Sign in and continue' }}
          </ion-button>
        </form>
        @if (error()) {
          <p role="alert">{{ error() }}</p>
        }
        <a routerLink="/">Return to Bookius</a>
      </main></ion-content
    >`,
})
export class BookingEmailSignInComponent {
  private readonly router = inject(Router);
  private readonly link: string;
  private readonly credentialLink: string;
  readonly error = signal('');
  readonly busy = signal(false);
  readonly emailFromStorage = signal(false);
  email = '';
  constructor() {
    inject(SneatAuthStateService);
    const target = window as Window & { __bookiusEmailReturn?: string };
    this.link = target.__bookiusEmailReturn || location.href;
    this.credentialLink =
      new URL(this.link).searchParams.get('link') || this.link;
    delete target.__bookiusEmailReturn;
    history.replaceState(null, '', location.pathname);
    const returnPath = bookingReturnPath(this.link);
    if (returnPath) {
      const ref = returnPath.split('/')[2]?.split('?')[0];
      this.email =
        localStorage.getItem(`bookius-contact-email:${ref}`) ||
        localStorage.getItem('emailForSignIn') ||
        '';
      this.emailFromStorage.set(!!this.email);
      if (this.email) void this.signIn();
    }
    if (!bookingReturnPath(this.link))
      this.error.set(
        'This booking sign-in link is invalid. Request a new link from the host.',
      );
  }
  async signIn() {
    if (this.busy() || !this.email.trim()) return;
    const path = bookingReturnPath(this.link);
    if (!path) {
      this.error.set('Invalid booking return path.');
      return;
    }
    this.busy.set(true);
    this.error.set('');
    try {
      const auth = getAuth();
      if (!isSignInWithEmailLink(auth, this.credentialLink))
        throw new Error('invalid link');
      await signInWithEmailLink(auth, this.email.trim(), this.credentialLink);
      await this.router.navigateByUrl(path, { replaceUrl: true });
    } catch {
      this.busy.set(false);
      this.emailFromStorage.set(false);
      this.error.set(
        'Unable to sign in. Check the email you entered, or request a fresh link.',
      );
    }
  }
}
