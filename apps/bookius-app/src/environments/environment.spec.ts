import { describe, expect, it, vi } from 'vitest';

// Angular's unit-test builder can import the app environment while preparing
// other specs. Reload it after installing this mock so test order cannot leave
// the localhost-selected environment cached.
vi.hoisted(() => vi.resetModules());

// Inspect the app's production input independently of localhost emulator selection.
vi.mock('@sneat/app', () => ({
  appEnvironmentConfig: (config: unknown) => config,
}));
import { bookiusAppEnvironmentConfig } from './environment';

describe('Bookius production authentication configuration', () => {
  it('uses popup sign-in with the shared Firebase-hosted OAuth helper', () => {
    expect(bookiusAppEnvironmentConfig.signInMethod).toBe('popup');
    expect(bookiusAppEnvironmentConfig.firebaseConfig.authDomain).toBe(
      'auth.sneat.co',
    );
    expect(bookiusAppEnvironmentConfig.firebaseConfig.projectId).toBe(
      'sneat-eur3-1',
    );
  });
});
