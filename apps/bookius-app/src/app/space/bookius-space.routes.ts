import { Route } from '@angular/router';
import {
  bookiusRoutes,
  BookiusSpaceMenuComponent,
} from '@sneat/extension-bookius-shared';
import { SpaceComponentBaseParams } from '@sneat/space-components';

// Thin, bookius-only space shell. It provides SpaceComponentBaseParams (which
// resolves the active space from the :spaceType/:spaceID route params) to all
// children, then mounts ONLY the Bookius routes.
export const bookiusSpaceRoutes: Route[] = [
  {
    path: '',
    providers: [SpaceComponentBaseParams],
    children: [
      {
        // Bookius-specific side menu (space selector + booking routes) instead
        // of the generic SpaceMenuComponent, which hardcodes every sneat-app
        // extension (Assets, Budget, Contacts, …) — none of which exist here.
        path: '',
        component: BookiusSpaceMenuComponent,
        outlet: 'menu',
      },
      {
        path: '',
        pathMatch: 'full',
        redirectTo: 'dashboard',
      },
      ...bookiusRoutes,
    ],
  },
];
