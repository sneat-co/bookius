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
import { BookiusBookingState } from '@sneat/extension-bookius-contract';

interface BookingRow {
  readonly title: string;
  readonly when: string;
  readonly state: BookiusBookingState;
}

@Component({
  selector: 'bookius-bookings-page',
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
        <ion-title>Bookings</ion-title>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-card>
        <ion-card-header>
          <ion-card-title>Booking management</ion-card-title>
        </ion-card-header>
        <ion-card-content>
          <ion-list>
            @for (booking of bookings; track booking.title) {
              <ion-item>
                <ion-label>
                  <h2>{{ booking.title }}</h2>
                  <p>{{ booking.when }}</p>
                </ion-label>
                <ion-badge slot="end">{{ booking.state }}</ion-badge>
              </ion-item>
            }
          </ion-list>
        </ion-card-content>
      </ion-card>
    </ion-content>
  `,
})
export class BookiusBookingsPageComponent {
  protected readonly bookings: readonly BookingRow[] = [
    {
      title: 'Sneat.co investment opportunity',
      when: 'Investor Call · waiting for host approval',
      state: 'requested',
    },
    {
      title: 'Office Meeting',
      when: 'Leicester room · confirmed in Calendarius',
      state: 'confirmed',
    },
  ];
}
