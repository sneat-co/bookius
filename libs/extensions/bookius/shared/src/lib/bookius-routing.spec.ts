import { bookiusRoutes } from './bookius-routing';

describe('bookiusRoutes', () => {
  it('exposes the dashboard route', () => {
    expect(bookiusRoutes.some((r) => r.path === 'dashboard')).toBe(true);
  });

  it('exposes booking management routes', () => {
    expect(bookiusRoutes.some((r) => r.path === 'booking-types')).toBe(true);
    expect(bookiusRoutes.some((r) => r.path === 'bookings')).toBe(true);
  });

  it('lazy-loads every route via loadComponent', () => {
    for (const route of bookiusRoutes.filter((r) => !r.redirectTo)) {
      expect(typeof route.loadComponent).toBe('function');
    }
  });
});
