import { describe, expect, it, vi } from 'vitest';

describe('Bookius production authentication configuration', () => {
  it('keeps OAuth popup and shared Firebase auth domain in production', async () => {
    vi.stubGlobal('location', new URL('https://bookius.sneat.co'));
    vi.resetModules();

    const { bookiusAppEnvironmentConfig } = await import('./environment');

    expect(bookiusAppEnvironmentConfig.signInMethod).toBe('popup');
    expect(bookiusAppEnvironmentConfig.firebaseConfig.authDomain).toBe(
      'auth.sneat.co',
    );
    expect(bookiusAppEnvironmentConfig.firebaseConfig.projectId).toBe(
      'sneat-eur3-1',
    );

    vi.unstubAllGlobals();
  });
});
