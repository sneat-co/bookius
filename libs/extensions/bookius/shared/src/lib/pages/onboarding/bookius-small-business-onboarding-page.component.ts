import { Component } from '@angular/core';
import {
  IonButton,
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

@Component({
  selector: 'bookius-small-business-onboarding-page',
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
    IonButton,
  ],
  template: `
    <ion-header>
      <ion-toolbar>
        <ion-buttons slot="start">
          <ion-menu-button />
        </ion-buttons>
        <ion-title>Small business</ion-title>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-card>
        <ion-card-header>
          <ion-card-title>Publish a booking page from a Space</ion-card-title>
        </ion-card-header>
        <ion-card-content>
          <ion-list>
            <ion-item>
              <ion-label>
                <h2>Create or select a Small Business Space</h2>
                <p>The Space owns members, contacts, permissions and bookings.</p>
              </ion-label>
            </ion-item>
            <ion-item>
              <ion-label>
                <h2>Choose a starter booking type</h2>
                <p>Consultation, demo, office meeting or a custom service.</p>
              </ion-label>
            </ion-item>
            <ion-item>
              <ion-label>
                <h2>Connect Calendarius availability</h2>
                <p>Bookius references availability; it does not duplicate schedules.</p>
              </ion-label>
            </ion-item>
          </ion-list>
          <ion-button expand="block">Create Small Business Space</ion-button>
        </ion-card-content>
      </ion-card>
    </ion-content>
  `,
})
export class BookiusSmallBusinessOnboardingPageComponent {}
