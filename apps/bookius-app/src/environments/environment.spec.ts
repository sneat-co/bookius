import { describe, expect, it, vi } from 'vitest';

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
