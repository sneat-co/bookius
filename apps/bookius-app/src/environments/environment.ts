import { appEnvironmentConfig } from '@sneat/app';
import { IEnvironmentConfig } from '@sneat/core';

// Single environment for Bookius — fail-safe by construction. appEnvironmentConfig
// returns this production config on every deployed domain and the Firebase
// emulator config only on localhost (decided at runtime from the hostname). No
// environment.prod.ts / fileReplacements: a mis-built or mis-deployed bundle can
// never point real users at the emulator.
//
// Reuses the shared Sneat production Firebase project (sneat-eur3-1) — Bookius
// shares auth, spaces and Firestore with the rest of the sneat ecosystem.
const sharedConfig = appEnvironmentConfig({
  production: true,
  agents: {},
  firebaseConfig: {
    projectId: 'sneat-eur3-1',
    appId: '1:588648831063:web:303af7e0c5f8a7b10d6b12',
    apiKey: 'AIzaSyCeQu1WC182yD0VHrRm4nHUxVf27fY-MLQ',
    // Cloudflare serves the app; Firebase Hosting serves its OAuth helper.
    authDomain: 'auth.sneat.co',
    messagingSenderId: '588648831063',
    measurementId: 'G-TYBDTV738R',
  },
});

export const bookiusAppEnvironmentConfig: IEnvironmentConfig = {
  ...sharedConfig,
  // Popup sign-in avoids redirect's cross-origin storage dependency when the
  // app and Firebase auth helper are hosted on different domains.
  signInMethod: 'popup',
  firebaseConfig: {
    ...sharedConfig.firebaseConfig,
    // Keep the Firebase OAuth helper explicit even if the shared helper
    // defaults authDomain based on the current hostname.
    authDomain: 'auth.sneat.co',
  },
};
