import { Component } from '@angular/core';
import {
  IonBadge,
  IonButtons,
  IonCard,
  IonCardContent,
  IonCardHeader,
  IonCardTitle,
  IonContent,
  IonHeader,
  IonItem,
  IonLabel,
  IonList,
  IonMenuButton,
  IonTitle,
  IonToolbar,
} from '@ionic/angular/standalone';
import { BookiusBookingTypeBrief } from '@sneat/extension-bookius-contract';

const starterBookingTypes: readonly BookiusBookingTypeBrief[] = [
  {
    id: 'investor-call',
    title: 'Investor Call',
    slug: 'investor-call',
    durationMinutes: 30,
    targetKind: 'person',
    confirmationMode: 'manual',
  },
  {
    id: 'consultation',
    title: 'Consultation',
    slug: 'consultation',
    durationMinutes: 45,
    targetKind: 'consultation',
    confirmationMode: 'automatic',
  },
  {
    id: 'demo',
    title: 'Demo',
    slug: 'demo',
    durationMinutes: 30,
    targetKind: 'service',
    confirmationMode: 'automatic',
  },
  {
    id: 'office-meeting',
    title: 'Office Meeting',
    slug: 'office-meeting',
    durationMinutes: 60,
    targetKind: 'meeting-room',
    confirmationMode: 'request',
  },
];

@Component({
  selector: 'bookius-booking-types-page',
  imports: [
    IonHeader,
    IonToolbar,
    IonButtons,
    IonMenuButton,
    IonTitle,
    IonContent,
    IonCard,
    IonCardHeader,
    IonCardTitle,
    IonCardContent,
    IonList,
    IonItem,
    IonLabel,
    IonBadge,
  ],
  template: `
    <ion-header>
      <ion-toolbar>
        <ion-buttons slot="start">
          <ion-menu-button />
        </ion-buttons>
        <ion-title>Booking types</ion-title>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-card>
        <ion-card-header>
          <ion-card-title>Starter booking types</ion-card-title>
        </ion-card-header>
        <ion-card-content>
          <ion-list>
            @for (type of bookingTypes; track type.id) {
              <ion-item>
                <ion-label>
                  <h2>{{ type.title }}</h2>
                  <p>
                    {{ type.durationMinutes }} min · {{ type.targetKind }} ·
                    {{ type.confirmationMode }} confirmation
                  </p>
                </ion-label>
                <ion-badge slot="end">{{ type.slug }}</ion-badge>
              </ion-item>
            }
          </ion-list>
        </ion-card-content>
      </ion-card>
    </ion-content>
  `,
})
export class BookiusBookingTypesPageComponent {
  protected readonly bookingTypes = starterBookingTypes;
}
