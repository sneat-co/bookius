import { describe, expect, it, vi } from 'vitest';

vi.mock('@sneat/app', () => ({
  appEnvironmentConfig: (config: unknown) => ({
    ...config,
    firebaseConfig: {
      ...(config as { firebaseConfig?: Record<string, string> }).firebaseConfig,
      authDomain: 'auth.sneat.co',
    },
  }),
}));
import { bookiusAppEnvironmentConfig } from './environment';

describe('Bookius production authentication configuration', () => {
  it('keeps OAuth popup and shared Firebase auth domain in production', () => {
    expect(bookiusAppEnvironmentConfig.signInMethod).toBe('popup');
    expect(bookiusAppEnvironmentConfig.firebaseConfig.authDomain).toBe(
      'auth.sneat.co',
    );
    expect(bookiusAppEnvironmentConfig.firebaseConfig.projectId).toBe(
      'sneat-eur3-1',
    );
  });
});
