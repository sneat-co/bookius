import { Component } from '@angular/core';
import { RouterLink } from '@angular/router';
import {
  IonButton,
  IonButtons,
  IonCard,
  IonCardContent,
  IonCardHeader,
  IonCardTitle,
  IonContent,
  IonHeader,
  IonIcon,
  IonItem,
  IonLabel,
  IonList,
  IonMenuButton,
  IonTitle,
  IonToolbar,
} from '@ionic/angular';

@Component({
  selector: 'bookius-dashboard-page',
  imports: [
    RouterLink,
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
    IonIcon,
    IonLabel,
    IonButton,
  ],
  template: `
    <ion-header>
      <ion-toolbar>
        <ion-buttons slot="start">
          <ion-menu-button />
        </ion-buttons>
        <ion-title>Bookius</ion-title>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-card>
        <ion-card-header>
          <ion-card-title>Booking dashboard</ion-card-title>
        </ion-card-header>
        <ion-card-content>
          <ion-list>
            <ion-item routerLink="../personal-booking"
              ><ion-label
                ><h2>Personal booking page</h2>
                <p>
                  Publish available times and view confirmed bookings.
                </p></ion-label
              ></ion-item
            >
            <ion-item routerLink="../booking-types">
              <ion-icon name="albums-outline" slot="start" />
              <ion-label>
                <h2>Booking types</h2>
                <p>Investor calls, consultations, demos and rooms.</p>
              </ion-label>
            </ion-item>
            <ion-item routerLink="../bookings">
              <ion-icon name="calendar-outline" slot="start" />
              <ion-label>
                <h2>Bookings</h2>
                <p>
                  Pending, confirmed, rescheduled and cancelled reservations.
                </p>
              </ion-label>
            </ion-item>
            <ion-item routerLink="../onboarding/small-business">
              <ion-icon name="business-outline" slot="start" />
              <ion-label>
                <h2>Small business setup</h2>
                <p>Create a Space and publish the first booking page.</p>
              </ion-label>
            </ion-item>
          </ion-list>
          <ion-button routerLink="../booking-types" expand="block">
            Create booking type
          </ion-button>
        </ion-card-content>
      </ion-card>
    </ion-content>
  `,
})
export class BookiusDashboardPageComponent {}
