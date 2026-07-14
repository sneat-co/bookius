import { Route } from '@angular/router';
import { SpaceComponentBaseParams } from '@sneat/space-components';
import { bookiusRoutes } from './bookius-routing';
import { BookiusSpaceMenuComponent } from './space-menu/bookius-space-menu.component';

export function bookiusSpaceRoutes(): Route[] {
  return [
    {
      path: '',
      providers: [SpaceComponentBaseParams],
      children: [
        { path: '', component: BookiusSpaceMenuComponent, outlet: 'menu' },
        ...bookiusRoutes,
      ],
    },
  ];
}
