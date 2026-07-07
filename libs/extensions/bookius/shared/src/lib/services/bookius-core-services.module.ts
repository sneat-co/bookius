import { NgModule } from '@angular/core';
import {
  IBookiusAppStateService,
  BookiusAppStateService,
} from './bookius-app-state.service';

// Provides Bookius shared UI-state services. The concrete BookiusService is
// provided here — it is bound to the BOOKIUS_SERVICE contract token by
// provideBookiusInternal() at app bootstrap (the app is the composition root).
@NgModule({
  providers: [
    {
      provide: IBookiusAppStateService,
      useClass: BookiusAppStateService,
    },
  ],
})
export class BookiusCoreServicesModule {}
