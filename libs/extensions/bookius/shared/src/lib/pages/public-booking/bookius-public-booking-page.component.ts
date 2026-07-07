import { Component, inject } from '@angular/core';
import { ActivatedRoute } from '@angular/router';
import {
  IonButton,
  IonCard,
  IonCardContent,
  IonCardHeader,
  IonCardTitle,
  IonContent,
  IonHeader,
  IonItem,
  IonLabel,
  IonList,
  IonTitle,
  IonToolbar,
} from '@ionic/angular/standalone';

@Component({
  selector: 'bookius-public-booking-page',
  imports: [
    IonHeader,
    IonToolbar,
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
        <ion-title>Bookius</ion-title>
      </ion-toolbar>
    </ion-header>
    <ion-content class="ion-padding">
      <ion-card>
        <ion-card-header>
          <ion-card-title>Book {{ handle || 'a meeting' }}</ion-card-title>
        </ion-card-header>
        <ion-card-content>
          <ion-list>
            <ion-item>
              <ion-label>
                <h2>{{ bookingType || 'Consultation' }}</h2>
                <p>{{ subject || 'Select a time and share your details.' }}</p>
              </ion-label>
            </ion-item>
            <ion-item>
              <ion-label>
                <h2>Availability</h2>
                <p>Slots come from Calendarius.</p>
              </ion-label>
            </ion-item>
            <ion-item>
              <ion-label>
                <h2>Contact details</h2>
                <p>Anonymous visitors can request or confirm a booking.</p>
              </ion-label>
            </ion-item>
          </ion-list>
          <ion-button expand="block">Request booking</ion-button>
        </ion-card-content>
      </ion-card>
    </ion-content>
  `,
})
export class BookiusPublicBookingPageComponent {
  private readonly route = inject(ActivatedRoute);
  protected readonly handle = this.route.snapshot.paramMap.get('handle');
  protected readonly bookingType = this.route.snapshot.queryParamMap.get('type');
  protected readonly subject = this.route.snapshot.queryParamMap.get('subject');
}
